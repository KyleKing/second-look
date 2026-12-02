package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kyleking/aragonite/diff"
	"github.com/kyleking/aragonite/generated"
	"github.com/kyleking/aragonite/highlight"

	"github.com/kyleking/second-look/internal/advisory"
	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/diag"
	"github.com/kyleking/second-look/internal/ghmd"
	"github.com/kyleking/second-look/internal/plan"
	"github.com/kyleking/second-look/internal/threads"
	"github.com/kyleking/second-look/internal/versions"
)

// The review's own body and note sit in the comment index space as sentinels.
// They are prose a person wrote and edits, so they have to be rows a cursor
// lands on, and they are not comments, so nothing acting on a comment finds one.
const (
	noComment  = -1
	reviewBody = -2
	reviewNote = -3
)

// noteLabel introduces a note and sets the column its continuation lines align
// to, so a wrapped note reads as one block rather than as a list.
const noteLabel = "note  "

// How wide prose is set. A comment measured to the full width of a wide
// terminal is hard to read back, and the margin keeps it off the right edge.
const (
	proseWidth = 88
	rightPad   = 2
	cardFloor  = 40
)

// A card spends its gutter inset, both borders with a space inside each, the
// cursor's column, and the scrollbar's, so its right edge is never cut.
const (
	cardBorder = 4
	cardChrome = cardBorder + 3 + 1 + trackWidth
)

func carded(width int) bool { return width >= cardFloor }

// cardCols is the measure a comment, a note, or the review's own prose is wrapped
// to. A frame under cardFloor draws plain rows, which keep the wider measure.
func cardCols(width, numWidth int) int {
	if !carded(width) {
		return min(width-numWidth-rail-rightPad, proseWidth)
	}

	return min(width-numWidth-cardChrome, proseWidth)
}

// folds records which notes are open against that default.
type folds map[int]bool

// shown reports whether a block is drawn in full. Everything is open until it
// is folded by hand: a note is the evidence for the comment above it, and one
// folded by default is one nobody reads.
func (f folds) shown(index int) bool { return f.shownFrom(index, true) }

// shownFrom is shown against a block's own default, for the blocks that start
// closed. A hand fold either way wins over it.
func (f folds) shownFrom(index int, open bool) bool {
	was, ok := f[index]
	if !ok {
		return open
	}

	return was
}

// folded is what z has put away by hand: a note, a run of removed lines, a
// hunk, or a whole file. Everything is open until it is in one of these maps,
// except a comment in the code view, which the marker folds by default.
type folded struct {
	notes folds
	// turns default the other way: an exchange is history and the comment as it
	// now reads is the thing being reviewed, so it is collapsed until asked for.
	turns map[int]bool
	hunks map[hunkAt]bool
	// skips is where a run's gathered skips have been opened by hand, which is
	// the one fold here that opens rather than closes.
	skips map[anchor]bool
	files map[string]bool
	gone  map[goneAt]bool
	// threads is a whole conversation folded to its heading. A thread is drawn
	// until somebody puts it away, except one GitHub marks resolved, which starts
	// folded.
	threads map[int]bool
	// blocks default the same way turns do. A <details> is collapsed on the web
	// and a screenful of tool output between two sentences is worse in a
	// terminal than it is there, so both stay shut until somebody asks.
	blocks map[blockAt]bool
	// members is a shape's file opened under its row, which starts as the row alone.
	members map[string]bool
	// chapters is a chapter closed to its heading, which hides every file in it.
	chapters map[string]bool
}

func newFolded() folded {
	return folded{
		notes: folds{}, turns: map[int]bool{}, hunks: map[hunkAt]bool{},
		skips: map[anchor]bool{}, files: map[string]bool{},
		gone: map[goneAt]bool{}, blocks: map[blockAt]bool{},
		threads: map[int]bool{}, members: map[string]bool{}, chapters: map[string]bool{},
	}
}

// foldResolved starts every conversation GitHub marks resolved folded to its heading.
func (f folded) foldResolved(ts []threads.Thread) {
	for i := range ts {
		if ts[i].Resolved {
			f.threads[i] = true
		}
	}
}

// foldMechanical starts every hunk the classifier found nothing to check in
// folded, the same default a generated file carries: what a machine wrote
// waits for somebody to ask, and za asks.
func (f folded) foldMechanical(mech map[hunkAt]string) {
	for at := range mech {
		f.hunks[at] = true
	}
}

// layout is what laying out a review takes beyond the review itself: the width
// to wrap to, which hunks are hidden because nothing in them changed, and what
// has been folded away by hand.
type layout struct {
	// drifted is every comment whose anchor no longer matches the diff, by id.
	drifted map[string]bool
	// notes is every open thread's comments, already segmented into the blocks
	// a terminal draws differently.
	notes map[noteAt][]ghmd.Block
	// lit is a fenced block's grammar, lexed the first time it is drawn and
	// kept after that, so a rebuild does not re-run the lexer over prose that
	// never changed.
	lit map[string][][]highlight.Span
	// grown is the file's own lines either side of a hunk, where a reader asked
	// for more than the patch carried. It is nil for every view but the diff.
	grown func(path string, hunk int, span [2]int) ([]row, []row)
	// writing is the review's own body being written, which draws its block
	// while both are empty so the editor has a place to stand.
	writing bool
	// trouble is what the checkers found, placed against this diff. Its zero
	// value draws no notes, which is every review before the pass answers.
	trouble diag.Placed
	// known is what osv.dev said against each version a lockfile moved to, and
	// answered is how the question went per lockfile. Both are empty until a
	// reader asks, because that question sends names off the laptop.
	known    map[advisory.Package][]advisory.Note
	answered map[string]asked
	// cards is what each dependency's registry said about the version a
	// lockfile moved to, and versioned is how the asking went per lockfile.
	// Both fill in after the first frame, which never waits on them.
	cards     map[advisory.Package]versions.Card
	versioned map[string]asked
	width     int
	hide      hider
	fold      folded
	// split pairs each removal with the addition that replaced it, so the two
	// sides of an edit share a row. It is the one renderer that changes which
	// rows exist rather than only how they are drawn.
	split bool
	// merged folds a paired removal into its addition's row, which the rich
	// unified look draws as one line with the cut text inside it. It too
	// changes which rows exist, so it is a layout rather than a paint.
	merged bool
	mates  map[diff.LineRef]diff.Line
	// mech is why a hunk that started folded is folded, which its row says so
	// the fold reads as a classification rather than a missing piece.
	mech map[hunkAt]string
	// made is what counts as written by a machine, which is grouped last and
	// folded until somebody asks for it.
	made generated.Set
	// plan is the chapters the review reads in, nil where the reader asked for
	// the diff's own order back, and folds is each file only fold chapters hold.
	plan  []plan.Chapter
	folds map[string]bool
	// tour draws the stops ahead of the chapters, each with its note above its hunk.
	tour  bool
	stops []plan.Stop
	// progress is how many of a file's hunks have been read and how many it
	// has, which is what a piece of a file cannot say about the whole of it.
	progress func(path string) (int, int)
	moved    map[diff.LineRef]diff.Move
	// atHead is how each search of the head for a shape's earlier line went,
	// and searches whether the head can be searched at all.
	atHead   map[string]headHits
	searches bool
	// asks is each ask by the line it hangs under, inFlight who each one still
	// being answered was put to, and failedAsks why one got no answer.
	asks       map[anchor][]askCard
	inFlight   map[string]string
	failedAsks map[string]string
	// verdicts is how each open finding stands, by thread index.
	verdicts map[int]string
	// answers is how each todo thread stands against the round being compared.
	answers map[int]answer
}

// shut reports whether a file is drawn as one row rather than in full. What a
// machine wrote starts that way and z opens it, which inverts the default the
// rest of the review has: everything else is open until it is folded by hand.
func (l layout) shut(path string) bool {
	return l.shutByDefault(path) != l.fold.files[path]
}

func (l layout) shutByDefault(path string) bool {
	if folds, planned := l.folds[path]; planned {
		return folds
	}

	return l.made.Match(path)
}

// taggedLit is a fenced block's grammar, read from the cache once a fence with
// that language and text has been lexed once.
func (l layout) taggedLit(lang string, lines []string) [][]highlight.Span {
	if lang == "" {
		return nil
	}

	key := lang + "\x00" + strings.Join(lines, "\n")

	if lit, ok := l.lit[key]; ok {
		return lit
	}

	lit := highlight.Tagged(lang, lines)
	l.lit[key] = lit

	return lit
}

// signature is the review's own prose, after the last hunk: the body, then the
// note under it. Both are written once the diff has been read, so they sit
// where the reading ends rather than above the thing they are a verdict on, and
// tab reaches them last for the same reason.
//
// Neither is drawn while both are empty, since writ[e] in the footer already
// offers the body. Once either holds text both are, so the other is there to
// fill. The body is open, since it is what posts; the note is folded, since it
// is the run log and its evidence is for later.
func signature(r *artifact.Review, lay layout, numWidth int) []row {
	if r.Body == "" && r.Note == "" && !lay.writing {
		return nil
	}

	avail := cardCols(lay.width, numWidth)

	body := prose(reviewBody, "REVIEW BODY", r.Body, rowComment, avail, lay)
	note := prose(reviewNote, "REVIEW NOTE", r.Note, rowNote, avail, lay)

	// A note that opens where the body ended reads as more of the body, so the
	// two are separated wherever either is drawn in full.
	if len(body) > 1 || len(note) > 1 {
		body = append(body, row{kind: rowComment, comment: reviewNote})
	}

	rows := append([]row{{kind: rowBlank, comment: -1}}, body...)

	return append(rows, note...)
}

// prose is one titled block of the review's own writing. The kind is what its
// lines are drawn as, so the note reads as local the way a comment's note does
// and the body reads as what will post.
func prose(index int, title, text string, kind rowKind, avail int, lay layout) []row {
	head := row{kind: rowComment, text: title, comment: index, head: true}

	if text == "" {
		head.text = title + "  empty"

		return []row{head}
	}

	// The body is what will post, so it is drawn in full: a review whose body
	// is folded is one you sign without reading. The note is the run log and
	// starts closed, the way a comment's note does not.
	lines := wrap(text, avail)
	if !lay.fold.notes.shownFrom(index, index == reviewBody) {
		head.text = fmt.Sprintf("%s  %s  ", title, plural(len(lines), "line"))
		head.folded = true

		return []row{keyed(head, readTick)}
	}

	rows := make([]row, 0, len(lines)+1)
	rows = append(rows, head)

	for _, line := range lines {
		rows = append(rows, row{kind: kind, text: line, comment: index})
	}

	return rows
}

// inRun is where a comment sits among the ones anchored to the same line. The
// zero value is a comment standing alone.
type inRun struct{ at, of int }

// aRun is how many comments on one line read as a run rather than as one.
const aRun = 2

// runWord numbers a comment inside its run, so the second of five reads as one
// of a set rather than as a comment on the next line down.
func (r inRun) runWord() string {
	if r.of < aRun {
		return ""
	}

	return fmt.Sprintf("  (%d of %d)", r.at, r.of)
}

// opens reports whether the run's own heading is the row above, which only the
// first of several is.
func (r inRun) opens() bool { return r.of >= aRun && r.at == 1 }

// runHead opens a group of comments anchored to one line. Three blocks
// separated by blank rows read as three comments on three consecutive lines,
// and the line they all answer has scrolled off the top by the last of them.
func runHead(a anchor, index, n int) []row {
	side := "line"
	if a.side == "LEFT" {
		side = "old line"
	}

	return []row{
		{kind: rowBlank, path: a.path, comment: index},
		{
			kind: rowComment, path: a.path, comment: index, head: true,
			text: fmt.Sprintf("%s on %s %d", capitalize(plural(n, "comment")), side, a.line),
		},
	}
}

// skipRows gathers a run's skipped comments below its live ones, as one row
// until somebody asks. A skip is a decision with a reason against it, so it is
// counted rather than dropped, and it stops costing a live comment's room on a
// line several comments answer.
func skipRows(r *artifact.Review, on []int, a anchor, path string, lay layout, numWidth int) []row {
	if len(on) == 0 {
		return nil
	}

	head := row{kind: rowBlank, path: path, comment: noComment, skips: a}
	if !lay.fold.skips[a] {
		return []row{head, keyed(row{
			kind: rowComment, path: path, comment: on[0], head: true, folded: true, skips: a,
			text: plural(len(on), "comment") + " skipped here  ",
			role: foldRole(lay.width),
		}, readTick)}
	}

	rows := []row{head, keyed(row{
		kind: rowComment, path: path, comment: on[0], head: true, skips: a,
		text: plural(len(on), "comment") + " skipped here  ",
	}, foldVerb)}

	for _, c := range on {
		rows = append(rows, commentRows(&r.Comments[c], c, path, lay, numWidth, inRun{})...)
	}

	return rows
}

// commentRows is one prepared comment: a card whose top edge names who wrote it,
// where it stands, and how much it matters, with the body at the contrast of
// the code it is about and the local note under it.
func commentRows(c *artifact.Comment, index int, path string, lay layout, numWidth int, run inRun) []row {
	avail := cardCols(lay.width, numWidth)

	var body []string
	if c.Body != "" {
		body = wrap(c.Body, avail)
	}

	rows := make([]row, 0, len(body)+4)

	// The run's heading is the row above, so a blank here would detach it.
	if !run.opens() {
		rows = append(rows, row{kind: rowBlank, path: path, comment: index})
	}

	rows = append(rows,
		row{
			kind: rowComment, path: path, comment: index, head: true,
			text:  commentTitle(c) + run.runWord() + driftWord(lay.drifted[c.ID]),
			aside: place(path, c.Side, firstOf(c.StartLine, c.Line), c.Line),
		})

	for _, line := range body {
		rows = append(rows, row{kind: rowComment, text: line, path: path, comment: index})
	}

	if c.Body == "" && c.InReplyTo != 0 && c.Status != artifact.StatusSkip {
		rows = append(rows, row{kind: rowNote, text: lay.unwrittenWord(c), path: path, comment: index})
	}

	rows = append(rows, turnRows(c, index, path, avail, lay)...)
	rows = append(rows, noteRows(c.Note, index, path, avail, lay)...)

	return framed(rows, row{kind: rowComment, path: path, comment: index}, lay.width)
}

func framed(rows []row, foot row, width int) []row {
	if !carded(width) {
		return rows
	}

	// A card has one top edge: a reply nested inside a thread's card marks its
	// first row a head so jumps land on it, and it still draws as body.
	topped := false
	for i := range rows {
		if rows[i].kind == rowBlank {
			continue
		}

		rows[i].role = roleBody
		if rows[i].head && !topped {
			rows[i].role = roleTop
			topped = true
		}
	}

	foot.role = roleFoot

	return append(rows, foot)
}

func foldRole(width int) cardRole {
	if !carded(width) {
		return 0
	}

	return roleFold
}

// commentTitle names who wrote a comment, where it stands, and how much it
// matters. The state keeps its glyph so a monochrome terminal still says whether
// the comment will post.
func commentTitle(c *artifact.Comment) string {
	parts := commentParts(c, false)

	if who := whoWord(c.Origin); who != "" {
		parts = append([]string{who}, parts...)
	}

	return strings.Join(parts, " · ")
}

// titled is a comment's title minus who wrote it: a reply inside its thread
// names the author beside the ⤶, so the status is all that follows.
func titled(c *artifact.Comment, inThread bool) string {
	return strings.Join(commentParts(c, inThread), " · ")
}

// commentParts is a title's pieces apart from who wrote it: the state, how
// much it matters, and what it answers. InThread drops the "reply to" a card
// inside its thread no longer has to say.
func commentParts(c *artifact.Comment, inThread bool) []string {
	parts := []string{statusGlyph(c.Status) + " " + c.Status}

	if c.Severity != "" {
		parts = append(parts, c.Severity)
	}

	if c.InReplyTo != 0 && !inThread {
		parts = append(parts, fmt.Sprintf("reply to %d", c.InReplyTo))
	}

	if c.Resolve {
		parts = append(parts, "won't fix · resolves")
	}

	if c.Status == artifact.StatusSkip && c.SkipReason != "" {
		parts = append(parts, c.SkipReason)
	}

	return parts
}

func whoWord(origin string) string {
	switch origin {
	case "":
		return ""
	case artifact.OriginMe:
		return youWord
	}

	return agentGlyph + " " + origin
}

const agentGlyph = "◆"

// youWord is what a comment of the reader's own calls its author.
const youWord = "you"

func agentOrigin(origin string) bool { return origin != "" && origin != artifact.OriginMe }

// driftWord marks a comment whose line no longer reads the way it did when the
// comment was written. The posting guard asks the same question and answers it
// too late to do anything about, so it is asked here as well.
func driftWord(drifted bool) string {
	if drifted {
		return " · ▲ line changed"
	}

	return ""
}

func noteRows(note string, index int, path string, avail int, lay layout) []row {
	if note == "" {
		return nil
	}

	lines := wrap(note, avail-len(noteLabel))
	if !lay.fold.notes.shown(index) {
		return []row{keyed(row{
			kind: rowNote, path: path, comment: index, folded: true,
			text: noteLabel + plural(len(lines), "line") + "  ",
		}, readTick)}
	}

	rows := make([]row, 0, len(lines))

	for i, line := range lines {
		text := strings.Repeat(" ", len(noteLabel)) + line
		if i == 0 {
			text = noteLabel + line
		}

		rows = append(rows, row{kind: rowNote, text: text, path: path, comment: index})
	}

	return rows
}

func place(path, side string, from, to int) string {
	where := rangeWord(filepath.Base(path), from, to)
	if side == artifact.SideLeft {
		where += " left"
	}

	return where
}

const turnLabel = "turns  "

// Collapsed, an exchange shows its last turn trimmed to lastLines and one line
// of the turn before it. Length is what makes a turn thread unreadable, so the
// collapsed shape is the design and za is the affordance.
const (
	lastLines   = 2
	beforeLines = 1
)

// turnRows is the exchange about a comment: what the author asked for and what
// the agent answered.
//
// It renders progressively because a comment three rounds deep is a page of
// prose sitting between the reader and the next hunk. The last thing said is
// what matters, the one before it says what it answers, and everything older is
// a count until it is asked for.
func turnRows(c *artifact.Comment, index int, path string, avail int, lay layout) []row {
	if len(c.Turns) == 0 {
		return nil
	}

	if lay.fold.turns[index] {
		rows := []row{keyed(row{
			kind: rowTurn, path: path, comment: index,
			text: turnLabel + plural(len(c.Turns), "turn") + "  ",
		}, foldVerb)}

		for i := range c.Turns {
			rows = append(rows, turnLines(&c.Turns[i], index, path, avail, 0)...)
		}

		return rows
	}

	head := keyed(row{kind: rowTurn, path: path, comment: index, folded: true, text: turnLabel + turnHead(c)}, readTick)
	rows := []row{head}

	at := len(c.Turns) - 1
	if at > 0 {
		rows = append(rows, turnLines(&c.Turns[at-1], index, path, avail, beforeLines)...)
	}

	return append(rows, turnLines(&c.Turns[at], index, path, avail, lastLines)...)
}

func turnHead(c *artifact.Comment) string {
	// The head counts what is not on screen: the last turn and the one before it
	// are drawn, so everything older is what the count is for.
	const drawn = 2

	if n := len(c.Turns) - drawn; n > 0 {
		return fmt.Sprintf("%s · %s earlier  ", plural(len(c.Turns), "turn"), plural(n, "turn"))
	}

	return plural(len(c.Turns), "turn") + "  "
}

// turnLines is one turn under its author, trimmed to at most keep lines, where
// zero keeps all of them.
func turnLines(t *artifact.Turn, index int, path string, avail, keep int) []row {
	lines := wrap(t.Body, avail-bodyIndent)

	trimmed := false
	if keep > 0 && len(lines) > keep {
		lines, trimmed = lines[:keep], true
	}

	rows := make([]row, 0, len(lines)+1)
	rows = append(rows, row{kind: rowTurn, text: "@" + t.Author, path: path, comment: index})

	for i, l := range lines {
		text := strings.Repeat(" ", bodyIndent) + l
		if trimmed && i == len(lines)-1 {
			text += "…"
		}

		rows = append(rows, row{kind: rowTurn, text: text, path: path, comment: index})
	}

	return rows
}
