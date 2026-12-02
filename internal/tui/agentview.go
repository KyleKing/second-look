package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kyleking/aragonite/tui/glyph"
	"github.com/kyleking/aragonite/tui/keyhint"
	"github.com/kyleking/aragonite/tui/vimtext"

	"github.com/kyleking/second-look/internal/acp"
)

// The pane's share of the frame in percent, focused and not.
const (
	agentShare = 85
	awayShare  = 28
)

const (
	gutterWidth = 2
	stepIndent  = 2
	markWidth   = 2
	tailGap     = 2
	// The title line and the footer around the focused pane.
	frameRows  = 2
	answerFold = 4
	// An earlier turn's answer taller than this folds to its first line.
	turnKeep = 8
	// A call's output keeps its tail, where a failure's error is.
	detailKeep = 12
	hintFloor  = 12
)

const (
	foldClosed = "▸ "
	foldOpen   = "▾ "
	selectBar  = "▌"
)

// paneView is the agent pane's focus and folds. Blocks are keyed by id so a
// selection or fold survives the transcript growing.
type paneView struct {
	away   bool
	browse bool
	sel    string
	// at is where a selection whose block was folded away falls back to.
	at    int
	folds map[string]bool
	chord rune
}

func (v *paneView) open(id string, dflt bool) bool {
	if o, ok := v.folds[id]; ok {
		return o
	}

	return dflt
}

func (v *paneView) set(id string, open bool) {
	if v.folds == nil {
		v.folds = map[string]bool{}
	}

	v.folds[id] = open
}

func (v *paneView) index(blocks []paneBlock) int {
	for i := range blocks {
		if blocks[i].id == v.sel {
			v.at = i

			return i
		}
	}

	v.at = clamp(v.at, len(blocks)-1)
	if len(blocks) > 0 {
		v.sel = blocks[v.at].id
	}

	return v.at
}

func (v *paneView) pick(blocks []paneBlock, i int) {
	if len(blocks) == 0 {
		return
	}

	v.at = clamp(i, len(blocks)-1)
	v.sel = blocks[v.at].id
}

type blockKind int

const (
	blockPrompt blockKind = iota
	blockActivity
	blockStep
	blockAnswer
	blockNote
)

// paneBlock is one stop of the transcript's cursor. Its title is cut before
// its tail, which is never cut.
type paneBlock struct {
	id     string
	kind   blockKind
	indent int
	mark   string
	title  string
	tail   string
	body   []string
	fold   bool
	open   bool
	gap    bool
	text   string
	where  []acp.Location
}

type turnEntry struct {
	at int
	e  acp.Entry
}

// agentTurn is a prompt and what it brought back. Output before the first
// prompt is a turn without one.
type agentTurn struct {
	hasYou  bool
	you     turnEntry
	entries []turnEntry
}

func agentTurns(entries []acp.Entry) []agentTurn {
	var turns []agentTurn

	for i, e := range entries {
		if e.Kind == acp.You {
			turns = append(turns, agentTurn{hasYou: true, you: turnEntry{at: i, e: e}})

			continue
		}

		if len(turns) == 0 {
			turns = append(turns, agentTurn{you: turnEntry{at: -1}})
		}

		last := len(turns) - 1
		turns[last].entries = append(turns[last].entries, turnEntry{at: i, e: e})
	}

	return turns
}

type turnState struct{ live, latest bool }

func (m *Model) agentBlocks(w int) []paneBlock {
	turns := agentTurns(m.agent.Entries())
	busy := m.agent.Busy() || m.agentSending

	out := make([]paneBlock, 0, len(turns))

	for i := range turns {
		last := i == len(turns)-1
		out = append(out, m.turnBlocks(turns[i], turnState{live: last && busy, latest: last}, w)...)
	}

	for i := 1; i < len(out); i++ {
		out[i].gap = out[i].kind == blockPrompt
	}

	return out
}

func (m *Model) turnBlocks(t agentTurn, st turnState, w int) []paneBlock {
	var (
		out                  []paneBlock
		steps, notes, answer []turnEntry
		took                 time.Duration
		end                  = turnDone
	)

	for _, te := range t.entries {
		switch te.e.Kind {
		case acp.End:
			end, took = turnEndWord(te.e.Text), te.e.Took
		case acp.Note:
			notes = append(notes, te)
		case acp.Agent:
			answer = append(answer, te)
		case acp.You, acp.Thought, acp.Tool, acp.Plan:
			steps = append(steps, answer...)
			steps = append(steps, te)
			answer = nil
		}
	}

	if t.hasYou {
		out = append(out, m.promptBlock(t.you, st, end, w))
	}

	if len(steps) > 0 {
		out = append(out, m.activityBlocks(t.you.at, steps, st, took, w)...)
	}

	for _, n := range notes {
		out = append(out, paneBlock{
			id: "e" + strconv.Itoa(n.at), kind: blockNote, mark: m.styles.warn.Render("! "),
			title: m.styles.warn.Render(firstLine(n.e.Text)), text: n.e.Text,
		})
	}

	if len(answer) > 0 {
		out = append(out, m.answerBlock(answer, st, w))
	}

	return out
}

const turnDone = "done"

func turnEndWord(reason string) string {
	if reason == "" || reason == "end_turn" {
		return turnDone
	}

	return reason
}

func (m *Model) promptBlock(you turnEntry, st turnState, end string, w int) paneBlock {
	face := m.styles.promptPast
	if st.latest {
		face = m.styles.promptNow
	}

	lines := wrap(you.e.Text, max(1, w-markWidth))
	if len(lines) == 0 {
		lines = []string{""}
	}

	b := paneBlock{
		id: "e" + strconv.Itoa(you.at), kind: blockPrompt, fold: len(lines) > 1,
		title: face.Render(lines[0]), text: you.e.Text,
	}
	b.open = m.agentView.open(b.id, st.live)
	b.mark = m.foldMark(b, face.Render("› "))

	var tail []string
	if b.fold && !b.open {
		tail = append(tail, m.styles.hunk.Render(plural(len(lines), "line")))
	}

	if !st.live {
		tail = append(tail, m.endFace(end).Render(end))
	}

	b.tail = strings.Join(tail, m.styles.hunk.Render(" · "))

	for _, l := range lines[1:] {
		b.body = append(b.body, strings.Repeat(" ", markWidth)+face.Render(l))
	}

	return b
}

func (m *Model) endFace(end string) lipgloss.Style {
	switch end {
	case turnDone, "interrupted", "canceled":
		return m.styles.hunk
	default:
		return m.styles.warn
	}
}

// activityBlocks draws a failed call even when its activity is folded.
func (m *Model) activityBlocks(you int, steps []turnEntry, st turnState, took time.Duration, w int) []paneBlock {
	head := paneBlock{id: "a" + strconv.Itoa(you), kind: blockActivity, fold: true}
	head.open = m.agentView.open(head.id, st.live)
	head.mark = m.foldMark(head, "")

	tail, current := m.activityTail(steps, took)
	head.tail = tail

	if st.live {
		head.title = m.styles.context.Render(current)
	}

	out := []paneBlock{head}

	for _, s := range steps {
		if head.open || (s.e.Kind == acp.Tool && s.e.Status == toolFailed) {
			out = append(out, m.stepBlock(s, st, w))
		}
	}

	return out
}

func (m *Model) activityTail(steps []turnEntry, took time.Duration) (string, string) {
	calls, failed, thoughts, current := 0, 0, 0, ""

	for _, s := range steps {
		switch s.e.Kind {
		case acp.Tool:
			calls++
			current = s.e.Text

			if s.e.Status == toolFailed {
				failed++
			}
		case acp.Thought:
			thoughts++
		case acp.You, acp.Agent, acp.Plan, acp.Note, acp.End:
		}
	}

	var tail []string
	if calls > 0 {
		tail = append(tail, m.styles.hunk.Render(plural(calls, "tool call")))
	}

	if failed > 0 {
		tail = append(tail, m.styles.fail.Render(fmt.Sprintf("%d failed", failed)))
	}

	if thoughts > 0 {
		tail = append(tail, m.styles.hunk.Render(plural(thoughts, "thought")))
	}

	if len(tail) == 0 {
		tail = append(tail, m.styles.hunk.Render(plural(len(steps), "step")))
	}

	if took >= time.Second {
		tail = append(tail, m.styles.hunk.Render(took.Round(time.Second).String()))
	}

	return strings.Join(tail, m.styles.hunk.Render(" · ")), current
}

const (
	toolFailed    = "failed"
	toolCompleted = "completed"
)

func (m *Model) stepBlock(s turnEntry, st turnState, w int) paneBlock {
	b := paneBlock{id: "e" + strconv.Itoa(s.at), kind: blockStep, indent: stepIndent, text: s.e.Text}
	inner := max(1, w-stepIndent-markWidth)

	var rows []string

	switch s.e.Kind {
	case acp.Tool:
		return m.toolBlock(b, s.e, inner)
	case acp.Thought:
		rows = m.markdownLines(s.e.Text, m.styles.note, inner)
		b.open = m.agentView.open(b.id, st.live)
	case acp.Plan:
		rows = m.markdownLines(s.e.Text, m.styles.hunk, inner)
		b.open = true
		b.mark = m.styles.hunk.Render("≡ ")
	case acp.You, acp.Agent, acp.Note, acp.End:
		rows = m.markdownLines(s.e.Text, m.styles.context, inner)
		b.open = m.agentView.open(b.id, true)
	}

	return m.textBlock(b, rows)
}

func (m *Model) textBlock(b paneBlock, rows []string) paneBlock {
	if len(rows) == 0 {
		rows = []string{""}
	}

	b.fold = b.fold || (b.mark == "" && len(rows) > 1)
	if !b.fold {
		b.open = true
	}

	b.title = rows[0]
	b.mark = m.foldMark(b, b.mark)

	if b.fold && !b.open {
		b.tail = m.styles.hunk.Render(plural(len(rows), "line"))
	}

	pre := strings.Repeat(" ", b.indent+markWidth)
	for _, r := range rows[1:] {
		b.body = append(b.body, pre+r)
	}

	return b
}

func (m *Model) toolBlock(b paneBlock, e acp.Entry, inner int) paneBlock {
	b.where, b.text = e.Where, e.Text+"\n"+e.Detail
	b.fold = e.Detail != ""
	b.open = m.agentView.open(b.id, e.Status == toolFailed)

	face, sign := m.styles.hunk, "✓"

	switch e.Status {
	case toolFailed:
		face, sign = m.styles.fail, "✗"
	case toolCompleted:
	default:
		face, sign = m.styles.context, "…"
	}

	b.mark = m.foldMark(b, m.styles.hunk.Render("· "))
	b.title = face.Render(sign + " " + e.Text)

	if e.Status != "" && e.Status != toolCompleted {
		b.tail = face.Render(strings.ReplaceAll(e.Status, "_", " "))
	}

	lines := wrap(e.Detail, max(1, inner-markWidth))
	if n := len(lines) - detailKeep; n > 0 {
		lines = append([]string{fmt.Sprintf("… %s above", plural(n, "line"))}, lines[n:]...)
	}

	pre := strings.Repeat(" ", b.indent+markWidth+markWidth)
	for _, l := range lines {
		b.body = append(b.body, m.styles.note.Render(pre+l))
	}

	return b
}

func (m *Model) answerBlock(run []turnEntry, st turnState, w int) paneBlock {
	face := m.styles.context
	if st.latest {
		face = m.styles.body
	}

	var rows []string

	texts := make([]string, 0, len(run))

	for i, te := range run {
		if i > 0 {
			rows = append(rows, "")
		}

		rows = append(rows, m.markdownLines(te.e.Text, face, max(1, w-markWidth))...)
		texts = append(texts, te.e.Text)
	}

	b := paneBlock{
		id: "e" + strconv.Itoa(run[0].at), kind: blockAnswer, text: strings.Join(texts, "\n"),
		fold: len(rows) > answerFold, mark: face.Render("● "),
	}
	b.open = m.agentView.open(b.id, st.latest || len(rows) <= turnKeep)

	if b.fold {
		b.mark = ""
	} else {
		b.open = true
	}

	return m.textBlock(b, rows)
}

func (m *Model) foldMark(b paneBlock, plain string) string {
	switch {
	case !b.fold:
		return plain
	case b.open:
		return m.styles.hintKey.Render(foldOpen)
	default:
		return m.styles.hintKey.Render(foldClosed)
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")

	return line
}

// blockHead keeps the tail whole and drops the hint before the title falls
// under hintFloor.
func (m *Model) blockHead(b paneBlock, w int, hint string) string {
	pre := strings.Repeat(" ", b.indent) + b.mark
	if b.mark == "" {
		pre += strings.Repeat(" ", markWidth)
	}

	tail := b.tail
	if hint != "" {
		withHint := strings.TrimSpace(tail + "   " + m.styles.footer.Render(hint))
		if w-textWidth(pre)-textWidth(withHint)-2 >= hintFloor {
			tail = withHint
		}
	}

	room := w - textWidth(pre)
	if tail != "" && b.title != "" {
		room -= textWidth(tail) + tailGap
	}

	if room < 1 {
		return cut(pre+tail, w)
	}

	head := pre + cut(b.title, room)
	if tail != "" && b.title != "" {
		head += "  "
	}

	return head + tail
}

func (m *Model) blockHint(b paneBlock) string {
	var keys []string

	if b.fold {
		word := "opens"
		if b.open {
			word = "folds"
		}

		keys = append(keys, enterKey+" "+word)
	}

	if _, ok := m.blockTarget(b); ok {
		keys = append(keys, "o diff")
	}

	return strings.Join(keys, " · ")
}

func (m *Model) drawnBlocks(blocks []paneBlock, w, sel int) ([]string, []int, []int) {
	var rows []string

	starts, ends := make([]int, 0, len(blocks)), make([]int, 0, len(blocks))

	for i := range blocks {
		b := &blocks[i]
		if b.gap {
			rows = append(rows, "")
		}

		gutter, hint := "  ", ""
		if i == sel {
			gutter, hint = m.styles.rail.Render(selectBar)+" ", m.blockHint(*b)
		}

		starts = append(starts, len(rows))
		rows = append(rows, gutter+m.blockHead(*b, w, hint))

		if b.open {
			for _, r := range b.body {
				rows = append(rows, gutter+cut(r, w))
			}
		}

		ends = append(ends, len(rows))
	}

	return rows, starts, ends
}

func (m *Model) blockWidth() int { return max(1, m.width-1-gutterWidth) }

func (m *Model) agentFocused() bool {
	return m.agentOpen && m.agent != nil && !m.agentView.away
}

// awayRows sizes the diff whether or not the pane is focused, so switching
// focus never moves the diff's scroll.
func (m *Model) awayRows() int {
	return max(paneFloor+1, m.height*awayShare/percent)
}

func (m *Model) agentFrame() []string {
	pane := m.height * agentShare / percent
	peek := m.height - frameRows - pane

	if peek < 0 {
		pane, peek = pane+peek, 0
	}

	out := append([]string{m.quietTitle()}, m.peekLines(peek)...)
	out = append(out, m.agentPane(pane, true)...)

	return append(out, m.agentFooter())
}

func (m *Model) quietTitle() string {
	parts := []string{m.name()}
	if t := glyph.Settle(m.about.Title); t != "" {
		parts = append(parts, t)
	}

	if m.about.Author != "" {
		parts = append(parts, m.about.Author)
	}

	return m.styles.behind.Render(cut(strings.Join(parts, "  "), m.width))
}

func (m *Model) peekLines(n int) []string {
	out := make([]string, 0, n)

	if n > 0 && !m.building && len(m.screen.rows) > 0 {
		var (
			lines []string
			at    int
		)

		lo, hi := max(0, m.cursor-n), min(len(m.screen.rows), m.cursor+n+1)
		for i := lo; i < hi; i++ {
			if i == m.cursor {
				at = len(lines)
			}

			lines = append(lines, m.renderRow(i, m.width-1)...)
		}

		from := clamp(at-n/2, len(lines)-n)
		for _, l := range lines[from:min(len(lines), from+n)] {
			out = append(out, m.fade(l))
		}
	}

	for len(out) < n {
		out = append(out, "")
	}

	return out
}

func (m *Model) fade(line string) string {
	return m.styles.behind.Render(cut(ansi.Strip(line), m.width))
}

// agentPane fades everything but a pending ask when unfocused.
func (m *Model) agentPane(total int, focused bool) []string {
	pinned := append([]string{""}, m.pinnedLines(focused)...)
	prompt := strings.Split(m.promptView(focused), "\n")
	room := max(0, total-1-len(pinned)-len(prompt))

	w := m.blockWidth()
	blocks := m.agentBlocks(w)

	sel := -1
	if focused && m.agentView.browse {
		sel = m.agentView.index(blocks)
	}

	rows, starts, ends := m.drawnBlocks(blocks, w, sel)
	if sel >= 0 {
		m.keepInView(len(rows), starts[sel], ends[sel], room)
	}

	hi := max(0, len(rows)-m.agentOff)
	lo := max(0, hi-room)

	out := make([]string, 1, total)
	out[0] = m.agentDivider(focused)

	for range room - (hi - lo) {
		out = append(out, "")
	}

	out = append(out, rows[lo:hi]...)

	if !focused {
		for i := range out[1:] {
			out[i+1] = m.fade(out[i+1])
		}

		for i := range prompt {
			prompt[i] = m.fade(prompt[i])
		}
	}

	out = append(append(out, pinned...), prompt...)
	if over := len(out) - total; over > 0 {
		out = out[over:]
	}

	return out
}

func (m *Model) keepInView(n, start, end, room int) {
	hi := n - m.agentOff
	lo := hi - room

	switch {
	case start < lo:
		hi = start + room
	case end > hi:
		hi = min(end, start+room)
	}

	m.agentOff = clamp(n-hi, n)
}

// agentDivider marks focus without color: a heavy rule when focused.
func (m *Model) agentDivider(focused bool) string {
	head := " " + m.agent.Name()
	if mode := m.agent.Mode(); mode != "" {
		head += " · " + mode
	}

	switch {
	case m.agentDead != nil:
		head += " · ended"
	case m.agent.Pending() != nil:
		head += " · waiting on you"
	}

	if n := len(m.agentQueue); n > 0 {
		head += " · " + strconv.Itoa(n) + " queued"
	}

	rule, face, badge := "─", m.styles.behind, ""
	if focused {
		rule, face = "━", m.styles.promptNow
		if !m.agentView.browse {
			badge = m.agentIn.Badge()
		}
	} else {
		head += " · tab returns"
	}

	width := m.width - textWidth(badge)
	if rest := width - textWidth(head) - 1; rest >= ruleFloor {
		head += " " + strings.Repeat(rule, rest)
	}

	return badge + face.Render(cut(head, width))
}

func (m *Model) pinnedLines(focused bool) []string {
	var out []string

	for _, q := range m.agentQueue {
		out = append(out, m.styles.note.Render(cut("  queued › "+firstLine(q), m.width)))
	}

	switch p := m.agent.Pending(); {
	case m.agentDead != nil:
		out = append(out, m.styles.warn.Render(cut("  the agent has ended · T starts it again", m.width)))
	case p != nil:
		out = append(out, m.askLines(p, focused)...)
	case m.agent.Busy() || m.agentSending:
		out = append(out, m.styles.promptNow.Render(cut("◐ "+m.workingLine(), m.width)))
	}

	return out
}

func (m *Model) askLines(p *acp.Permit, focused bool) []string {
	title := p.Title
	if title == "" {
		title = p.Tool
	}

	opts := make([]string, len(p.Options))
	for i, o := range p.Options {
		opts[i] = fmt.Sprintf("%d %s", i+1, o.Name)
	}

	answer := strings.Join(opts, "   ") + "   esc declines"
	if !focused {
		answer = "tab to answer"
	}

	bar := m.styles.warn.Render(selectBar) + " "
	face := m.styles.warn.Bold(true)

	return []string{
		bar + face.Render(cut(m.agent.Name()+" asks to run: "+title, m.width-gutterWidth)),
		bar + face.Render(cut(answer, m.width-gutterWidth)),
	}
}

func (m *Model) workingLine() string {
	line := "working…"
	if !m.agentSince.IsZero() {
		line += " " + time.Since(m.agentSince).Round(agentTickEvery).String()
	}

	return line
}

func (m *Model) promptView(focused bool) string {
	view := m.agentIn.View(max(1, m.width-agentPad))
	if focused && !m.agentView.browse {
		return view
	}

	lines := strings.Split(view, "\n")
	for i := range lines {
		lines[i] = m.styles.behind.Render(ansi.Strip(lines[i]))
	}

	return strings.Join(lines, "\n")
}

func (m *Model) agentFooter() string {
	hints := m.agentHints()

	if m.status == "" {
		return " " + keyhint.Fit(footerStyles(m.styles), hints, m.width-1)
	}

	face := m.styles.footer
	if m.failed {
		face = m.styles.fail
	}

	status := face.Render(cut(m.status, m.width-1))
	room := m.width - textWidth(status) - statusGap

	if line := wholeHints(footerStyles(m.styles), hints, room); line != "" {
		return " " + status + "  " + line
	}

	return " " + status
}

func (m *Model) agentHints() []keyhint.Hint {
	hint := func(k, what string, priority int) keyhint.Hint {
		return keyhint.Hint{Key: k, What: what, Priority: priority}
	}

	if p := m.agent.Pending(); p != nil {
		return []keyhint.Hint{
			hint(fmt.Sprintf("1-%d", len(p.Options)), "answer", shedLast),
			hint(escKey, "decline", shedLast),
			hint(tabKey, "the diff", shedLater),
		}
	}

	var out []keyhint.Hint

	if m.agentView.browse {
		out = append(out,
			hint(walkKeys, "block", shedLater),
			hint("enter/za", "fold", shedLast),
			hint("zR/zM", "all", shedFirst),
			hint("]]/[[", "turn", shedFirst))

		blocks := m.agentBlocks(m.blockWidth())
		if len(blocks) > 0 {
			if _, ok := m.blockTarget(blocks[m.agentView.index(blocks)]); ok {
				out = append(out, hint("o", "in the diff", shedLast))
			}
		}

		out = append(out, hint("i/esc", "prompt", shedLater))
	} else {
		out = append(out,
			hint(enterKey, "send", shedLast),
			hint(upKey, "transcript", shedLast))
	}

	out = append(out, hint(tabKey, "the diff", shedLast))

	if m.agentDead == nil {
		if m.agent.Busy() || m.agentSending {
			out = append(out, hint(keyOf(m.keys.Interrupt), "interrupt", shedLast))
		} else if m.agentView.browse {
			out = append(out, hint(keyOf(m.keys.EndPane), "end", shedFirst))
		}

		if n := len(m.review.Todos()); n > 0 {
			out = append(out, hint(keyOf(m.keys.SendSet), "hand "+plural(n, "todo"), shedLater))
		} else if len(m.review.Comments) == 0 {
			out = append(out, hint(keyOf(m.keys.SendSet), "ask for a draft", shedLater))
		}
	}

	if !m.agentView.browse {
		leave := "leave"
		if m.agentIn.Mode() == vimtext.Insert && m.vim {
			leave = "normal"
		}

		out = append(out, hint(escKey, leave, shedLater))
	}

	return out
}

func (m *Model) browseKey(msg tea.KeyPressMsg) {
	blocks := m.agentBlocks(m.blockWidth())
	if len(blocks) == 0 {
		m.agentView.browse = false

		return
	}

	v := &m.agentView
	at := v.index(blocks)

	if c := v.chord; c != 0 {
		v.chord = 0
		m.browseChord(c, msg.String(), blocks, at)

		return
	}

	switch k := msg.String(); k {
	case "j", downKey:
		if at == len(blocks)-1 {
			v.browse = false
			m.agentOff = 0
		} else {
			v.pick(blocks, at+1)
		}
	case "k", upKey:
		v.pick(blocks, at-1)
	case "G", endKey:
		v.pick(blocks, len(blocks)-1)
	case homeKey:
		v.pick(blocks, 0)
	case enterKey:
		m.toggleBlock(blocks[at])
	case "]", "[", "z", "g":
		v.chord = rune(k[0])
	case "o":
		m.showInDiff(blocks[at])
	case "i", "a", escKey:
		v.browse = false
		m.agentOff = 0
	default:
		if key.Matches(msg, m.keys.HalfUp) || key.Matches(msg, m.keys.HalfDown) {
			m.halfStep(blocks, at, key.Matches(msg, m.keys.HalfUp))
		}
	}
}

func (m *Model) browseChord(c rune, k string, blocks []paneBlock, at int) {
	switch c {
	case '[', ']':
		if string(c) == k {
			m.stepTurn(blocks, at, c == ']')
		}
	case 'z':
		switch k {
		case "a":
			m.toggleBlock(blocks[at])
		case "R":
			m.foldBlocks(true)
		case "M":
			for i := at; i >= 0; i-- {
				if blocks[i].kind != blockStep {
					m.agentView.pick(blocks, i)

					break
				}
			}

			m.foldBlocks(false)
		}
	case 'g':
		if k == "g" {
			m.agentView.pick(blocks, 0)
		}
	}
}

func (m *Model) toggleBlock(b paneBlock) {
	if b.fold {
		m.agentView.set(b.id, !b.open)
	}
}

// foldBlocks repeats because opening an activity reveals more blocks.
func (m *Model) foldBlocks(open bool) {
	w := m.blockWidth()

	for {
		changed := false

		blocks := m.agentBlocks(w)
		for i := range blocks {
			if blocks[i].fold && blocks[i].open != open {
				m.agentView.set(blocks[i].id, open)
				changed = true
			}
		}

		if !changed || !open {
			return
		}
	}
}

func (m *Model) stepTurn(blocks []paneBlock, at int, forward bool) {
	step := -1
	if forward {
		step = 1
	}

	for i := at + step; i >= 0 && i < len(blocks); i += step {
		if blocks[i].kind == blockPrompt {
			m.agentView.pick(blocks, i)

			return
		}
	}
}

func (m *Model) halfStep(blocks []paneBlock, at int, up bool) {
	rows := 0
	step := 1

	if up {
		step = -1
	}

	half := m.height * agentShare / percent / scrollHalf

	i := at
	for i+step >= 0 && i+step < len(blocks) && rows < half {
		i += step
		rows += 1 + len(blocks[i].body)
	}

	m.agentView.pick(blocks, i)
}

type diffSpot struct {
	path string
	line int
}

var pathLine = regexp.MustCompile(`([A-Za-z0-9_.@/-]+\.[A-Za-z0-9]+):(\d+)`)

func (m *Model) blockTarget(b paneBlock) (diffSpot, bool) {
	for _, l := range b.where {
		if p, ok := m.diffFile(l.Path); ok {
			return diffSpot{path: p, line: l.Line}, true
		}
	}

	for _, hit := range pathLine.FindAllStringSubmatch(b.text, -1) {
		if p, ok := m.diffFile(hit[1]); ok {
			n, _ := strconv.Atoi(hit[2]) //nolint:errcheck // the pattern holds digits only

			return diffSpot{path: p, line: n}, true
		}
	}

	return diffSpot{}, false
}

// diffFile matches an agent's absolute path by suffix, and a short name only
// when one file ends in it.
func (m *Model) diffFile(path string) (string, bool) {
	var (
		short string
		hits  int
	)

	for i := range m.diff.Files {
		p := filePath(&m.diff.Files[i])

		switch {
		case path == p, strings.HasSuffix(path, "/"+p):
			return p, true
		case strings.HasSuffix(p, "/"+path):
			short = p
			hits++
		}
	}

	return short, hits == 1
}

func (m *Model) showInDiff(b paneBlock) {
	at, ok := m.blockTarget(b)
	if !ok {
		m.say("this block names no file in the diff", false)

		return
	}

	i := m.rowFor(at)
	if i < 0 {
		m.say(at.path+" is not drawn in this view", false)

		return
	}

	from := m.snapshot()
	m.cursor = i
	m.agentView.away = true
	m.reveal()
	m.jumpedFrom(from)
	m.say(fmt.Sprintf("%s:%d · tab goes back to the agent", at.path, at.line), false)
}

func (m *Model) rowFor(at diffSpot) int {
	best, gap, heading := -1, 0, -1

	for i := range m.screen.rows {
		r := &m.screen.rows[i]
		if r.path != at.path {
			continue
		}

		switch {
		case r.kind == rowFile && heading < 0:
			heading = i
		case r.kind != rowCode || r.line.New == 0:
		case r.line.New == at.line:
			return i
		case best < 0 || abs(r.line.New-at.line) < gap:
			best, gap = i, abs(r.line.New-at.line)
		}
	}

	if best >= 0 {
		return best
	}

	return heading
}
