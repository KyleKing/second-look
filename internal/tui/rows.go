package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kyleking/aragonite/diff"
	"github.com/kyleking/aragonite/highlight"
	"github.com/kyleking/aragonite/tui/icons"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/diag"
	"github.com/kyleking/second-look/internal/humanize"
	"github.com/kyleking/second-look/internal/order"
	"github.com/kyleking/second-look/internal/threads"
)

// Gutter widths: indent is the two columns a header block is inset by, and
// rail is what the numbers plus the comment rail take from a comment's width.
const (
	indent = 2
	rail   = 4
	// A continuation line is inset by bodyIndent under the name or the marker
	// that introduces it.
	bodyIndent = 2
)

type rowKind int

const (
	rowGroup rowKind = iota
	rowFile
	rowHunk
	rowCode
	rowComment
	rowNote
	rowTurn
	rowGone
	rowThread
	rowTrouble
	rowBlank
	rowPeek
	// A tour stop draws as its heading, then its what and then above its hunk.
	rowStop
	rowWhat
	rowThen
	// A shape chapter's own rows: its section labels, a row per member, and a
	// row per file at head still carrying what the members carried.
	rowShape
	// A question asked about a range, drawn as a card under the line it ends on.
	rowAsk
	// The line above a moved run, naming where its other end is.
	rowMoved
)

// cardRole is which part of a card a row draws.
type cardRole byte

const (
	// The top row opens a card and names it.
	roleTop cardRole = iota + 1
	roleBody
	// The foot row closes a card, and the cursor passes over it.
	roleFoot
	// A folded card is drawn as one rule with its title in it.
	roleFold
)

// passed reports whether the cursor moves over a row rather than resting on it.
func passed(r row) bool { return r.role == roleFoot || r.gap }

// gapped closes a card hanging off a line with a blank, so the next line of
// code does not read as part of it.
func gapped(rows []row, path string) []row {
	if len(rows) == 0 || rows[len(rows)-1].role != roleFoot {
		return rows
	}

	return append(rows, row{kind: rowBlank, path: path, comment: noComment, gap: true})
}

// row is one rendered line of the review screen. Comments occupy rows of their
// own so the cursor lands on prose the same way it lands on code.
type row struct {
	kind rowKind
	text string
	line diff.Line
	// mate is the other side of the same edit, drawn beside line where the
	// renderer is side by side and ignored everywhere else. A row answering only
	// one side leaves it zero.
	mate diff.Line
	path string
	// comment indexes Review.Comments for every row of a comment block, so an
	// action taken anywhere inside the block finds it.
	comment int
	// thread indexes the open threads for every row of a thread block. It is
	// only read where kind is rowThread, so its zero elsewhere means nothing.
	thread int
	// note indexes the comment inside that thread, and block names what the row
	// folds inside that comment, offset so zero means it folds nothing.
	note  int
	block int
	// spans draws the row in pieces where its text is read end to end across
	// them, and is nil for a row drawn in one face.
	spans []chunk
	// lit is the grammar's reading of a line of fenced code inside a comment,
	// and nil on every row that is not one.
	lit []highlight.Span
	// around marks a line read out of the file rather than out of the diff,
	// which is context somebody asked for rather than context the patch
	// carried.
	around bool
	// shared marks a changed line of a shape's file that the shape itself makes.
	shared bool
	// gap marks the blank closing what hangs off a line, which the cursor passes over.
	gap bool
	// whole marks a line of a file the change creates or deletes, whose heading
	// already says every line is on one side.
	whole bool
	// current marks the row under the cursor, which the rich renderer lights.
	current bool
	// role is which part of a card the row draws, and zero outside any card.
	role cardRole
	// aside is what a card's top edge says at its right end.
	aside string
	// answer is the word a thread's top edge carries after its title, and
	// answered says whether the face is the good one.
	answer   string
	answered bool
	// hunk numbers the @@ block a row belongs to, across the whole diff, and is
	// zero for a row that belongs to none.
	hunk int
	// head marks the first row of a comment block, which is where a jump lands.
	head bool
	// resolved marks a thread's head whose conversation is settled, which the
	// thread motion skips the same way it would skip a hunk with nothing left
	// in it. Read only where kind is rowThread.
	resolved bool
	// inThread marks a staged reply drawn inside its thread's card. Its thread
	// field names the card it stands in, so a fold from it closes the
	// conversation rather than the reply alone.
	inThread bool
	// folded marks a row standing in for lines it is hiding, which is what za
	// inverts.
	folded bool
	// toggle is the fold marker the row draws before its text, zero for none.
	toggle toggle
	// gone marks a row belonging to a run of removed lines, numbered by the
	// line the run started on. Zero belongs to no run.
	gone int
	// run is how many comments the run this row belongs to holds, and zero for
	// a row outside one. The line a run answers scrolls away before the last of
	// them is read, so it is pinned while a row carrying this is at the top.
	run int
	// skips names the line whose skipped comments a row stands for, and is empty
	// on every other row.
	skips anchor
	// severity is how much a checker's note wants attention, read only where
	// kind is rowTrouble.
	severity diag.Severity
	// site is the place a peek or a shape row opens, read only where kind is one of those.
	site diag.Site
	// refs is the hunks a shape chapter's member row stands for.
	refs []order.Ref
	// ask indexes the plan's asks, read only where kind is rowAsk.
	ask int
}

// screen is the flattened review: the diff with each open thread and each
// prepared comment inserted under the line it anchors to.
type screen struct {
	rows     []row
	numWidth int
	// groups is what the diff view drew, each starting at the row heads holds.
	groups []planGroup
	heads  []int
}

// build flattens the diff and the prepared review into rows at the given width.
// A comment whose path is absent from the diff is listed at the end rather than
// dropped, because a comment nobody can see is a comment nobody can retract.
func build(r *artifact.Review, d *diff.Diff, ts []threads.Thread, lay layout) screen {
	// A row is 400 bytes, so growing the slice by doubling copies the screen
	// over again on every build; one row per diff line plus a heading and a
	// gap per file is the usual size, and anything past it still grows.
	s := screen{numWidth: numberWidth(d), rows: make([]row, 0, diffRows(d)+2*len(d.Files))}
	byLine := indexComments(r, ts)
	byThread := indexThreads(ts)
	placed := make([]bool, len(r.Comments))

	groups := lay.groups(d)
	ctx := fileCtx{
		d: d, r: r, ts: ts, byLine: byLine, byThread: byThread,
		placed: placed, lay: lay, split: splitFiles(groups), grown: lay.grown,
		icons: loadStyles().icons,
	}

	s.groups = groups

	for _, g := range groups {
		s.heads = append(s.heads, len(s.rows))
		s.rows = append(s.rows, row{kind: rowBlank, comment: -1, gap: true})

		if lay.named(g, len(groups)) {
			s.rows = append(s.rows, g.headRow(lay))
		}

		if lay.tour {
			s.rows = append(s.rows, lay.stopNotes(g)...)
		}

		if g.stop == 0 && lay.fold.chapters[g.name] {
			s.claimGroup(g, ctx)

			continue
		}

		if p := lay.patternOf(g); p != nil {
			s.rows = s.appendShape(s.rows, p, ctx)

			continue
		}

		for _, at := range g.parts {
			s.rows = s.appendFile(s.rows, &d.Files[at.file], at, ctx)
		}
	}

	s = s.appendUnanchored(r, ts, placed, lay)
	s.rows = append(s.rows, signature(r, lay, s.numWidth)...)

	return s
}

// appendFile is one file: its name, whatever it says about itself, and every hunk
// with the threads and comments that hang off each line.
//
// A file is drawn in pieces where the reading order gathered its hunks into
// more than one group, and the heading says so: a reader who does not know they
// are looking at half a file draws the wrong conclusion from it. The wanted
// hunks are this piece's own, and nil is all of them.
//
// The rows are appended to dst rather than returned on their own, because a
// row is 400 bytes and a file's worth copied into the screen afterwards was a
// third of building it.
func (s screen) appendFile(dst []row, f *diff.File, at part, c fileCtx) []row {
	p := filePath(f)
	span := bounds(f)

	merged := mergedHunk(f, at, c, span)
	head := spanned(row{kind: rowFile, path: p, comment: noComment, hunk: merged},
		append(pathSpans(p, c.icons), muted(c.lay.partWord(p, c.split[at.path])+sizeWord(f, at.hunks)))...)

	if c.lay.shut(p) {
		return append(dst, foldedFile(f, head, at, c)...)
	}

	head.toggle = toggleOpen
	rows := slices.Grow(dst, len(f.Lines)+1)
	rows = append(rows, head)
	rows = append(rows, fileNotes(f, p)...)

	hunk, folded := 0, 0
	lines := &pairer{
		split: c.lay.split, merged: c.lay.merged, mates: c.lay.mates,
		path: p, out: &rows, whole: f.Created() || f.Deleted(),
		hang: s.hanger(p, c.r, c.ts, c.byLine, c.byThread, c.placed, c.lay),
		lead: movedRow(p, c.lay.moved),
	}

	hide := false

	var below []row

	for _, l := range f.Lines {
		if at.hunks != nil && !at.hunks[l.Hunk] {
			continue
		}

		if l.Hunk != hunk {
			// A change block never spans two hunks, so the pending one closes
			// before the next heading is drawn.
			lines.flush()
			rows = append(rows, below...)
			below = nil
			lines.hunk, hunk = l.Hunk, l.Hunk

			var head *row

			// The tests walk the file, so they are asked once per hunk rather
			// than once per line.
			head, hide = hunkRow(c.d, c.lay, hunkAt{Path: p, Hunk: hunk}, span[hunk])

			if head == nil {
				folded++
			} else {
				if hunk != merged {
					rows = append(rows, *head)
				}

				var above []row

				above, below = c.grown(p, hunk, span[hunk])
				rows = append(rows, above...)
			}
		}

		if hide {
			claim(c.byLine, c.placed, p, l)

			continue
		}

		lines.take(l)
	}

	lines.flush()
	rows = append(rows, below...)

	if folded > 0 {
		rows = append(rows, row{
			kind: rowHunk, path: p, comment: noComment,
			text: plural(folded, "hunk") + " hidden: " + c.lay.hide.why,
		})
	}

	return rows
}

// fileCtx is what laying out one file needs beyond the file itself, shared
// across every file of the review so it travels as one value rather than as
// eight arguments repeated at each call.
type fileCtx struct {
	d        *diff.Diff
	r        *artifact.Review
	ts       []threads.Thread
	byLine   map[anchor][]int
	byThread map[anchor][]int
	placed   []bool
	lay      layout
	// split is how many other places each file is also drawn in.
	split map[string]int
	// grown is the file's own lines either side of a hunk, for a reader who
	// asked for more than the patch carried.
	grown func(path string, hunk int, span [2]int) ([]row, []row)
	// icons draws each file's type beside its name.
	icons icons.Set
}

// fileNotes is what a file says about itself before its first hunk: why it
// carries no lines.
func fileNotes(f *diff.File, p string) []row {
	var out []row

	if f.Note != "" {
		out = append(out, row{kind: rowHunk, text: f.Note, path: p, comment: noComment})
	}

	return out
}

// hanger answers with the threads and comments sitting on one line, which
// follow the row that line was drawn on: side by side, that row carries two
// lines and both hang off it.
func (s screen) hanger(
	p string, r *artifact.Review, ts []threads.Thread,
	byLine, byThread map[anchor][]int, placed []bool, lay layout,
) func(diff.Line) []row {
	return func(l diff.Line) []row {
		a := anchorOf(p, l)
		out := make([]row, 0, len(byThread[a])+len(byLine[a]))

		// What a checker says about the line comes before what anyone said
		// about it: it is a fact about the code rather than a turn in a
		// conversation, and a reply to it reads as an answer.
		if l.New > 0 {
			out = append(out, troubleRows(lay.trouble.On[diag.Anchor{Path: p, Line: l.New}],
				p, s.numWidth, lay.width)...)
		}

		// An answer to a thread on this line belongs inside that thread's card,
		// not under it as a card of its own. A reply whose thread anchors
		// elsewhere stays on its own, since pretending it landed in one it did
		// not is worse than a detached card.
		replies, free := claimReplies(r, ts, byLine[a], byThread[a], placed)

		// What is already on GitHub comes before what this pass is adding, so a
		// comment reads as an answer to the conversation above it.
		for _, t := range byThread[a] {
			out = append(out, threadRows(&ts[t], t, p, s.numWidth, lay, replies[t], r)...)
		}

		live, skipped := live(r, free)
		run := inRun{of: len(live)}

		at := len(out)

		if run.of >= aRun {
			out = append(out, runHead(a, live[0], run.of)...)
		}

		for _, c := range live {
			run.at++
			out = append(out, commentRows(&r.Comments[c], c, p, lay, s.numWidth, run)...)
		}

		out = append(out, skipRows(r, skipped, a, p, lay, s.numWidth)...)

		for _, c := range lay.asks[a] {
			out = append(out, askRows(c, lay, s.numWidth)...)
		}

		if run.of >= aRun {
			for i := at; i < len(out); i++ {
				out[i].run = run.of
			}
		}

		return gapped(out, p)
	}
}

// claimReplies sorts the line's staged comments into the replies each thread
// here claims and the comments that stand alone, marking every one placed.
func claimReplies(
	r *artifact.Review, ts []threads.Thread, at, open []int, placed []bool,
) (map[int][]int, []int) {
	replies := map[int][]int{}
	var free []int

	for _, c := range at {
		placed[c] = true
		to, claimed := r.Comments[c].InReplyTo, false

		if to != 0 {
			for _, t := range open {
				if ts[t].ReplyTo() == to {
					replies[t] = append(replies[t], c)
					claimed = true

					break
				}
			}
		}

		if !claimed {
			free = append(free, c)
		}
	}

	return replies, free
}

// movedRow names where a moved run's other end is, above the run's first line.
func movedRow(p string, moved map[diff.LineRef]diff.Move) func(diff.Line) []row {
	return func(l diff.Line) []row {
		mv, ok := moved[refOf(p, l)]
		if !ok || !mv.First {
			return nil
		}

		dir := "from"
		if l.Kind == diff.KindRemove {
			dir = "to"
		}

		return []row{{
			kind: rowMoved, path: p, comment: noComment, hunk: l.Hunk,
			text: fmt.Sprintf("%s moved %s %s:%d", plural(mv.Lines, "line"), dir, mv.Path, mv.Line),
		}}
	}
}

// otherEnd moves the cursor from a moved run's note to the run's other end,
// with the note kept on the jump list so ctrl-o comes back.
func (m *Model) otherEnd() {
	if m.cursor+1 >= len(m.screen.rows) {
		return
	}

	first := m.screen.rows[m.cursor+1]
	line := first.line

	if _, ok := m.moves[refOf(first.path, line)]; !ok {
		line = first.mate
	}

	mv := m.moves[refOf(first.path, line)]

	for i := range m.screen.rows {
		r := &m.screen.rows[i]
		if r.kind != rowCode || r.path != mv.Path {
			continue
		}

		for _, l := range []diff.Line{r.line, r.mate} {
			far := (l.Kind == diff.KindRemove && l.Old == mv.Line) || (l.Kind == diff.KindAdd && l.New == mv.Line)
			if far && l.Kind != line.Kind {
				m.jumps.push(m.snapshot())
				m.cursor = i
				m.reveal()

				return
			}
		}
	}

	m.say("the other end of this move is not drawn; zR opens everything", false)
}

// hunkRow is one hunk's own row and whether its lines are held back. A hunk the
// current fold level hides has no row at all and is counted instead; one folded
// by hand keeps its row and says so.
func hunkRow(d *diff.Diff, lay layout, at hunkAt, span [2]int) (*row, bool) {
	if lay.hide.skip != nil && lay.hide.skip(at.Path, at.Hunk) {
		return nil, true
	}

	if lay.fold.hunks[at] {
		why := lay.mech[at]
		if why != "" {
			why += "  "
		}

		r := keyed(row{
			kind: rowHunk, text: spanWord(span) + why,
			path: at.Path, comment: noComment, hunk: at.Hunk, folded: true,
		}, openVerb)

		return &r, true
	}

	// The row stays whatever it has to say, being what ]h and ]u walk and what
	// carries the read mark.
	r := row{
		kind: rowHunk, comment: noComment, path: at.Path, hunk: at.Hunk,
		text: strings.TrimPrefix(hunkContext(hunkHeader(d, at.Hunk)), "  "),
	}
	if at.Hunk > 0 {
		r.toggle = toggleOpen
	}

	return &r, false
}

// hunkContext is the declaration git named after a hunk's line numbers, which
// is the only thing a diff says about what encloses it.
func hunkContext(header string) string {
	at := strings.Index(header, "@@ ")
	if at < 0 {
		return ""
	}

	rest := strings.Index(header[at+3:], "@@")
	if rest < 0 {
		return ""
	}

	return strings.TrimSpace(header[at+3+rest+2:])
}

// mergedHunk is the hunk a file's heading stands in for, and zero where it
// stands in for nothing. A file drawing one hunk whose own row would say
// nothing is that hunk, and a hunk git named a declaration for keeps its row.
// Claiming one on both rows sends a motion over hunks to it twice.
func mergedHunk(f *diff.File, at part, c fileCtx, span map[int][2]int) int {
	only := onlyHunk(f, at.hunks)
	if only == 0 {
		return 0
	}

	head, _ := hunkRow(c.d, c.lay, hunkAt{Path: filePath(f), Hunk: only}, span[only])
	if head == nil || head.text != "" {
		return 0
	}

	return only
}

// onlyHunk is the number of the one hunk a file draws here, and zero where it
// draws none or several.
func onlyHunk(f *diff.File, wanted map[int]bool) int {
	only := 0

	for _, l := range f.Lines {
		if l.Hunk == 0 || l.Hunk == only || (wanted != nil && !wanted[l.Hunk]) {
			continue
		}

		if only != 0 {
			return 0
		}

		only = l.Hunk
	}

	return only
}

// spanWord names a hunk by the lines it covers in the file as it now reads,
// which is how a reader asks about one. A folded hunk needs it: several of them
// in one file are otherwise the same row several times.
func spanWord(span [2]int) string {
	if span[1] == 0 {
		return ""
	}

	if span[0] == span[1] {
		return "line " + strconv.Itoa(span[0]) + "  "
	}

	return "lines " + strconv.Itoa(span[0]) + "-" + strconv.Itoa(span[1]) + "  "
}

// sizeWord is what a file asks somebody to read, drawn on its own heading so
// the frame answers how much is left without the header saying it.
const (
	createdGlyph = "✚"
	deletedGlyph = "✘"
)

func sizeWord(f *diff.File, wanted map[int]bool) string {
	var added, removed int

	for _, l := range f.Lines {
		if wanted != nil && !wanted[l.Hunk] {
			continue
		}

		switch l.Kind {
		case diff.KindAdd:
			added++
		case diff.KindRemove:
			removed++
		}
	}

	switch {
	case added == 0 && removed == 0:
		return ""
	case f.Created():
		return "  " + createdGlyph + " new file  +" + humanize.Count(added)
	case f.Deleted():
		return "  " + deletedGlyph + " deleted  -" + humanize.Count(removed)
	}

	return "  +" + humanize.Count(added) + " -" + humanize.Count(removed)
}

// claim marks the comments anchored to a line without drawing them, so a hunk
// folded away does not send its comments to the list of what the diff no longer
// carries, which is where a review staged against a head that moved goes.
func claim(byLine map[anchor][]int, placed []bool, p string, l diff.Line) {
	for _, c := range byLine[anchorOf(p, l)] {
		placed[c] = true
	}
}

// staged is what a folded file is holding, since a fold that hid work would
// make the outline the one view that cannot be trusted.
func staged(r *artifact.Review, path string, ts []threads.Thread) string {
	c := countFor(r, path, ts)
	if n := c.ready + c.draft + c.todo; n > 0 {
		return plural(n, "comment")
	}

	return ""
}

// appendUnanchored lists comments no diff line claimed. Staging refuses those,
// so reaching one means the diff moved under a review that was already staged.
func (s screen) appendUnanchored(
	r *artifact.Review, ts []threads.Thread, placed []bool, lay layout,
) screen {
	var loose []int

	for i := range r.Comments {
		if !placed[i] {
			loose = append(loose, i)
		}
	}

	if len(loose) == 0 {
		return s
	}

	s.rows = append(s.rows, row{kind: rowBlank, comment: -1},
		row{kind: rowFile, text: fmt.Sprintf("not in this diff (%d)", len(loose)), comment: -1})

	for _, i := range loose {
		c := &r.Comments[i]
		where := fmt.Sprintf("%s %s %d", c.Path, c.Side, c.Line)

		if c.InReplyTo != 0 && c.Path == "" {
			where = fmt.Sprintf("answers comment %d, not in the cached threads", c.InReplyTo)
			if t := threads.For(ts, c.InReplyTo); t != nil {
				where = fmt.Sprintf("answers comment %d on %s %s %d", c.InReplyTo, t.Path, t.Side, t.Line)
				c = hungFrom(c, ts)
			}
		}

		s.rows = append(s.rows, row{kind: rowHunk, text: where, comment: -1})
		s.rows = append(s.rows, commentRows(c, i, c.Path, lay, s.numWidth, inRun{})...)
	}

	return s
}

// anchor identifies the diff line a comment points at. A context line carries
// both a pre-image and a post-image number, so it answers to a comment on
// either side.
type anchor struct {
	path string
	side string
	line int
}

func anchorOf(path string, l diff.Line) anchor {
	if l.Kind == diff.KindRemove {
		return anchor{path: path, side: artifact.SideLeft, line: l.Old}
	}

	return anchor{path: path, side: artifact.SideRight, line: l.New}
}

// indexComments groups staged comments by the diff line they anchor to. A
// reply is allowed to carry no anchor of its own, and one without hangs where
// the comment it answers hangs, so its thread's card claims it.
func indexComments(r *artifact.Review, ts []threads.Thread) map[anchor][]int {
	out := make(map[anchor][]int, len(r.Comments))

	for i := range r.Comments {
		c := &r.Comments[i]
		a := anchor{path: c.Path, side: c.Side, line: c.Line}

		if c.Path == "" {
			if t := threads.For(ts, c.InReplyTo); t != nil {
				a = anchor{path: t.Path, side: t.Side, line: t.Line}
			}
		}

		out[a] = append(out[a], i)
	}

	return out
}

// buildList is the review without the diff: every comment that will post,
// under the file it belongs to, with the counts on the heading.
//
// It is the same rows the diff view uses, so every motion, the search, and
// every action work in it unchanged. Skipped comments are counted rather than
// listed: a finding considered and declined is worth recording and not worth
// re-reading, and the diff view still shows it where it sits.
func buildList(r *artifact.Review, d *diff.Diff, ts []threads.Thread, lay layout) screen {
	s := screen{numWidth: numberWidth(d)}

	for _, path := range commentPaths(r, ts) {
		c := countFor(r, path, ts)
		s.rows = append(s.rows, row{kind: rowBlank, comment: -1}, row{
			kind: rowFile, path: path, comment: -1,
			text: path + "  " + strings.Join(c.words(), " · "),
		})

		for i := range r.Comments {
			if onPath(&r.Comments[i], ts) != path || r.Comments[i].Status == artifact.StatusSkip {
				continue
			}

			s.rows = append(s.rows, commentRows(hungFrom(&r.Comments[i], ts), i, path, lay, s.numWidth, inRun{})...)
		}
	}

	if len(s.rows) == 0 {
		s.rows = append(s.rows, row{kind: rowBlank, comment: -1},
			row{kind: rowFile, text: "no comments staged", comment: -1})
	}

	s.rows = append(s.rows, signature(r, lay, s.numWidth)...)

	return s
}

// hungFrom is the comment as it sits in the diff: a reply that carries no
// anchor of its own takes its thread's, so its card names a real line.
func hungFrom(c *artifact.Comment, ts []threads.Thread) *artifact.Comment {
	if c.Path != "" {
		return c
	}

	t := threads.For(ts, c.InReplyTo)
	if t == nil {
		return c
	}

	at := *c
	at.Path, at.Side, at.Line, at.StartLine = t.Path, t.Side, t.Line, 0

	return &at
}

// onPath is the file a comment belongs to: its own, or the file of the thread
// a reply that carries no anchor answers.
func onPath(c *artifact.Comment, ts []threads.Thread) string {
	if c.Path == "" {
		if t := threads.For(ts, c.InReplyTo); t != nil {
			return t.Path
		}
	}

	return c.Path
}

// commentPaths is every file a comment sits on, in the order the diff carries
// them, so the list reads in the same order as the diff behind it.
func commentPaths(r *artifact.Review, ts []threads.Thread) []string {
	seenPath := map[string]bool{}

	var out []string

	for i := range r.Comments {
		if p := onPath(&r.Comments[i], ts); p != "" && !seenPath[p] {
			seenPath[p] = true

			out = append(out, p)
		}
	}

	return out
}

func countFor(r *artifact.Review, path string, ts []threads.Thread) tally {
	var out tally

	for i := range r.Comments {
		if onPath(&r.Comments[i], ts) != path {
			continue
		}

		switch r.Comments[i].Status {
		case artifact.StatusReady:
			out.ready++
		case artifact.StatusDraft:
			out.draft++
		case artifact.StatusSkip:
			out.skip++
		case artifact.StatusTodo:
			out.todo++
		}
	}

	return out
}

// indexThreads groups the open threads by the diff line they anchor to, the
// same way staged comments are grouped, so both render under the same line.
func indexThreads(ts []threads.Thread) map[anchor][]int {
	out := make(map[anchor][]int, len(ts))

	for i := range ts {
		t := &ts[i]
		out[anchor{path: t.Path, side: t.Side, line: t.Line}] = append(
			out[anchor{path: t.Path, side: t.Side, line: t.Line}], i,
		)
	}

	return out
}

const rootDir = "(root)"

// dirOf is the directory part of a diff path. A diff always spells paths with
// forward slashes whatever the platform, so this does not go through path/filepath.
func dirOf(p string) string {
	if at := strings.LastIndexByte(p, '/'); at > 0 {
		return p[:at]
	}

	return rootDir
}

func hunkCount(f *diff.File) int {
	last, n := 0, 0

	for _, l := range f.Lines {
		if l.Hunk != last {
			last = l.Hunk
			n++
		}
	}

	return n
}

func filePath(f *diff.File) string {
	if f.NewPath != "" {
		return f.NewPath
	}

	return f.OldPath
}

func hunkHeader(d *diff.Diff, hunk int) string {
	if hunk >= 1 && hunk <= len(d.Headers) {
		return d.Headers[hunk-1]
	}

	return "@@"
}

// numberWidth sizes the line-number gutter to the widest number in the diff, so
// the code column does not shift between files.
func numberWidth(d *diff.Diff) int {
	const narrowest = 3

	widest := 0

	for i := range d.Files {
		for _, l := range d.Files[i].Lines {
			widest = max(widest, l.Old, l.New)
		}
	}

	return max(narrowest, len(strconv.Itoa(widest)))
}

// wrap breaks text at word boundaries in terminal cells, keeping any line
// breaks the author wrote. A word wider than the frame is broken rather than
// left to be truncated: a sentence in a script that puts no spaces between its
// words is one word, and dropping all but the first line of it loses the
// comment.
//
// A line's own indent is kept, and a line that opens a list item is wrapped
// under its text rather than under its marker, so where one item ends and the
// next begins survives the wrap. An agent writes in lists and a review read
// back as one paragraph is a review nobody finds the second finding in.
func wrap(text string, width int) []string {
	if text == "" {
		return nil
	}

	if width < 1 {
		width = 1
	}

	var out []string
	for _, para := range strings.Split(text, "\n") {
		out = append(out, wrapLine(para, width)...)
	}

	return out
}

func wrapLine(para string, width int) []string {
	body := strings.TrimLeft(para, " \t")
	lead := strings.Repeat(" ", textWidth(strings.ReplaceAll(para[:len(para)-len(body)], "\t", "    ")))
	pad := lead + strings.Repeat(" ", marker(body))
	avail := max(1, width-textWidth(pad))

	var (
		out  []string
		line string
	)

	for _, word := range strings.Fields(body) {
		switch {
		case line == "":
			line = word
		case textWidth(line)+1+textWidth(word) <= avail:
			line += " " + word

			continue
		default:
			out = append(out, line)
			line = word
		}

		if textWidth(line) > avail {
			chunks := split(line, avail)
			out = append(out, chunks[:len(chunks)-1]...)
			line = chunks[len(chunks)-1]
		}
	}

	out = append(out, line)

	for i := range out {
		if i == 0 {
			out[i] = lead + out[i]

			continue
		}

		out[i] = pad + out[i]
	}

	return out
}

// bulletWidth is the marker and the space after it, which is what a bullet or a
// single-digit number costs.
const bulletWidth = 2

// marker is how wide the list marker opening a line is, and zero for a line
// that opens no list. The bullets are the ones an agent writes in markdown.
func marker(body string) int {
	if len(body) > 1 && strings.ContainsRune("-*+", rune(body[0])) && body[1] == ' ' {
		return bulletWidth
	}

	digits := 0
	for digits < len(body) && body[digits] >= '0' && body[digits] <= '9' {
		digits++
	}

	if digits == 0 || digits+1 >= len(body) ||
		(body[digits] != '.' && body[digits] != ')') || body[digits+1] != ' ' {
		return 0
	}

	return digits + bulletWidth
}

// split breaks one over-wide word into frame-sized pieces, measured in cells so
// a double-width glyph is never left straddling the edge.
func split(word string, width int) []string {
	var (
		out  []string
		line string
	)

	for _, r := range word {
		if textWidth(line)+textWidth(string(r)) > width {
			out = append(out, line)
			line = ""
		}

		line += string(r)
	}

	return append(out, line)
}

// plural is humanize's, under a short name because this package counts things
// on nearly every row it draws.
func plural(n int, what string) string { return humanize.Plural(n, what) }

// live splits a line's comments into the ones that will post and the ones a
// decision has already been taken against. Below the length that reads as a
// run there is nothing to gather, and a lone skip drawn as a count would hide
// the only thing said about the line.
func live(r *artifact.Review, on []int) ([]int, []int) {
	if len(on) < aRun {
		return on, nil
	}

	out, skipped := make([]int, 0, len(on)), []int{}

	for _, c := range on {
		if r.Comments[c].Status == artifact.StatusSkip {
			skipped = append(skipped, c)

			continue
		}

		out = append(out, c)
	}

	return out, skipped
}

// claimGroup marks the comments on a closed chapter's lines as placed, so
// they stay under the chapter rather than falling to the end of the review.
func (s screen) claimGroup(g planGroup, c fileCtx) {
	for _, at := range g.parts {
		f := &c.d.Files[at.file]
		for _, l := range f.Lines {
			if at.hunks == nil || at.hunks[l.Hunk] {
				claim(c.byLine, c.placed, at.path, l)
			}
		}
	}
}
