package tui

import (
	"fmt"
	"strings"

	"github.com/kyleking/aragonite/tui/glyph"

	"github.com/kyleking/second-look/internal/acp"
	"github.com/kyleking/second-look/internal/agents"
	"github.com/kyleking/second-look/internal/labels"
)

const headerRows = 2

const titleFloor = 24

const (
	rankKept = iota
	rankProblem
	rankJudge
	rankAgent
	rankRead
	rankAuthor
	rankLabels
)

type fact struct {
	text string
	rank int
}

// title is the review's name and title, then only what needs the reader: who
// wrote it, what to judge, an agent waiting, how far the reading has got, and
// anything wrong. The counts of what the review holds are on the i page.
func (m *Model) title() string {
	name := m.styles.title.Render(m.name())
	facts := m.facts()
	about := glyph.Settle(m.about.Title)

	for limit := rankLabels; ; limit-- {
		right := joinFacts(facts, limit)
		room := m.width - textWidth(m.name()) - textWidth(right) - indent - 1
		want := min(textWidth(about), titleFloor)
		if limit == rankLabels {
			want = textWidth(about)
		}

		// A problem outranks the title, so the title gives way before a problem is dropped.
		if limit > rankProblem && room < want {
			continue
		}

		left := name
		if room >= len(shortestTitle) && about != "" {
			left += "  " + m.styles.body.Render(cut(about, room))
		}

		gap := max(1, m.width-textWidth(left)-textWidth(right))

		return cut(left+strings.Repeat(" ", gap)+m.styles.subtitle.Render(right), m.width)
	}
}

const shortestTitle = "        "

// headerGap separates the header's facts. Space groups them where a dot between
// every pair made five facts read as one run-on line.
const headerGap = "   "

func joinFacts(facts []fact, limit int) string {
	var out []string

	for _, f := range facts {
		if f.rank <= limit {
			out = append(out, f.text)
		}
	}

	return strings.Join(out, headerGap)
}

func (m *Model) facts() []fact {
	var out []fact

	add := func(rank int, text string) {
		if text != "" {
			out = append(out, fact{text: text, rank: rank})
		}
	}

	add(rankAuthor, m.about.Author)
	add(rankLabels, labels.Tags(m.about.Labels))
	add(rankJudge, m.judgeWord())
	if m.agent != nil && m.agentDead == nil && m.agent.Pending() != nil {
		add(rankProblem, m.agentAsks())
	} else {
		add(rankAgent, m.agentAsks())
	}
	add(rankRead, m.readCount())

	if m.newHead != "" {
		add(rankKept, "head moved to "+short(m.newHead))
	}

	if word := m.treeWord(); word != "" {
		add(rankKept, m.styles.warn.Render(word))
	}

	if m.verifying {
		add(rankProblem, m.styles.note.Render("checking head…"))
	}

	if word := m.troubleWord(); word != "" {
		add(rankProblem, m.styles.warn.Render(word))
	}

	if n := len(m.plan.Problems); n > 0 {
		add(rankProblem, m.styles.warn.Render(plural(n, "plan problem")+", i says"))
	}

	add(rankKept, m.position())

	return out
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
