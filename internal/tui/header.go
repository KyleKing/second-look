package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/kyleking/aragonite/tui/glyph"

	"github.com/kyleking/second-look/internal/acp"
	"github.com/kyleking/second-look/internal/agents"
	"github.com/kyleking/second-look/internal/labels"
)

const headerRows = 2

// headParts is the line's pieces in the order they are drawn: what needs the
// reader, who wrote it, the title, and on the right what is wrong and where the
// cursor is. The labels go before the title is cut, and the title before the
// problems, the last of which goes first.
type headParts struct {
	needs  []string
	author string
	labels string
	title  string
	wrong  []string
	kept   []string
}

func (m *Model) headParts() headParts {
	h := headParts{author: m.about.Author, labels: labels.Tags(m.about.Labels), title: glyph.Settle(m.about.Title)}

	for _, w := range []string{m.agentAsks(), m.judgeWord(), m.readCount()} {
		if w != "" {
			h.needs = append(h.needs, w)
		}
	}

	if m.newHead != "" {
		h.kept = append(h.kept, m.styles.warn.Render("head moved to "+short(m.newHead)))
	}

	if m.verifying {
		h.wrong = append(h.wrong, m.styles.note.Render("checking head…"))
	}

	for _, w := range []string{m.treeWord(), m.troubleWord(), m.planWord()} {
		if w != "" {
			h.wrong = append(h.wrong, m.styles.warn.Render(w))
		}
	}

	h.kept = append(h.kept, m.position())

	return h
}

// title is the header line. While the agent pane holds focus everything but
// what needs the reader is faded, so the asks stay findable.
func (m *Model) title() string { return m.headLine(false) }

func (m *Model) headLine(quiet bool) string {
	h := m.headParts()
	paint := func(st lipgloss.Style) lipgloss.Style {
		if quiet {
			return m.styles.behind
		}

		return st
	}

	needs := strings.Join(h.needs, headerGap)

	lead := []string{paint(m.styles.title).Render(m.name())}
	if needs != "" {
		lead = append(lead, needs)
	}

	if h.author != "" {
		lead = append(lead, paint(m.styles.subtitle).Render(h.author))
	}

	base := strings.Join(lead, headerGap)
	if h.labels != "" {
		with := base + headerGap + paint(m.styles.subtitle).Render(h.labels)
		if m.headRoom(with, h.wrong, h.kept) >= textWidth(h.title) {
			base = with
		}
	}

	wrong := h.wrong
	for len(wrong) > 0 && m.headRoom(base, wrong, h.kept) < 0 {
		wrong = wrong[:len(wrong)-1]
	}

	right := strings.Join(append(slices.Clone(wrong), h.kept...), headerGap)
	left := base

	if room := m.headRoom(base, wrong, h.kept); room >= len(shortestTitle) && h.title != "" {
		left += headerGap + paint(m.styles.body).Render(cut(h.title, room))
	}

	gap := max(1, m.width-textWidth(left)-textWidth(right))

	return cut(left+strings.Repeat(" ", gap)+paint(m.styles.subtitle).Render(right), m.width)
}

// headRoom is the cells left for the title between left and the right side.
func (m *Model) headRoom(left string, wrong, kept []string) int {
	right := strings.Join(append(slices.Clone(wrong), kept...), headerGap)

	return m.width - textWidth(left) - textWidth(right) - len(headerGap) - 1
}

const shortestTitle = "        "

// headerGap separates the header's facts. Space groups them where a dot between
// every pair made five facts read as one run-on line.
const headerGap = "   "

// planWord is what the header says when the reading plan could not place
// something, which the i page lists.
func (m *Model) planWord() string {
	n := len(m.plan.Problems)
	if n == 0 {
		return ""
	}

	return fmt.Sprintf("plan: %s · i", plural(n, "issue"))
}

// agentAsks is the agent's state where it waits on the reader (blocked, asking,
// ended, or done), and empty while it works, sits idle, or has never run.
func (m *Model) agentAsks() string {
	waiting := m.agentState == agents.Blocked || m.agentState == agents.Done
	if m.agent != nil {
		waiting = m.agentDead != nil || m.agent.Pending() != nil ||
			(!m.agent.Busy() && !m.agentSending && lastKind(m.agent) == acp.End)
	}

	if !waiting {
		return ""
	}

	return m.agentWord()
}

// sizeLine is how many files the diff touches and the lines it adds and removes.
func sizeLine(files []fileStat) string {
	added, removed := 0, 0

	for _, f := range files {
		added += f.added
		removed += f.removed
	}

	return plural(len(files), "file") + fmt.Sprintf(" · +%d −%d", added, removed)
}

// agentNotes counts the staged comments an agent wrote.
func (m *Model) agentNotes() []string {
	n := 0

	for i := range m.review.Comments {
		if agentOrigin(m.review.Comments[i].Origin) {
			n++
		}
	}

	if n == 0 {
		return nil
	}

	return []string{fmt.Sprintf("%s %d agent", agentGlyph, n)}
}

func (m *Model) modes(files []fileStat) string {
	sep := m.styles.hunk.Render(headerGap)
	words := make([]string, 0, 6)

	for _, w := range []string{
		m.sinceHeader(), m.outlineWord(), m.view.String(), m.outsideWord(), m.drawnWord(), m.orderWord(), m.fileWord(),
	} {
		if w = strings.TrimSpace(w); w != "" {
			words = append(words, m.styles.hunk.Render(w))
		}
	}

	right := strings.Join(words, sep)
	room := m.width - textWidth(right) - indent

	if room < 1 {
		return cut(right, m.width)
	}

	line := m.strip(files, room)
	if m.touring() {
		line = m.tourStrip(room, !m.tourWide())
	}

	return line + strings.Repeat(" ", max(1, m.width-textWidth(line)-textWidth(right))) + right
}

func (m *Model) drawnWord() string {
	if m.drawn == opening {
		return ""
	}

	return m.drawn.String()
}
