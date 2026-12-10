package tui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/kyleking/aragonite/diff"
)

// CheckKind is a checker that runs only when asked for by name.
type CheckKind int

// The checkers Q offers.
const (
	CheckSlop CheckKind = iota
	CheckContext
	CheckProve
)

// CheckRequest is what a checker is asked, taken from the review as it stands.
type CheckRequest struct {
	Kind CheckKind
	// Head is the commit under review and Subject the pull request's title.
	Head    string
	Subject string
	// Paths are the files the change touches, deleted ones included.
	Paths []string
}

// CheckResult is one run: Text goes to the note, and Skip is why a run never
// started, said in the footer only.
type CheckResult struct {
	Text   string
	Failed bool
	Skip   string
}

// CheckRun runs one requested checker in the review's checkout.
type CheckRun func(ctx context.Context, req CheckRequest) CheckResult

// WithChecks lets Q run checkers against the review's checkout. Without it the
// key says there is no checkout to run in.
func WithChecks(run CheckRun) Option {
	return func(m *Model) { m.checks = run }
}

// checkedMsg carries a finished run.
type checkedMsg struct {
	kind CheckKind
	res  CheckResult
}

func checkName(k CheckKind) string {
	switch k {
	case CheckContext:
		return "detest context"
	case CheckProve:
		return "detest prove"
	default:
		return "slop-strata change"
	}
}

// checkObjects are what Q accepts; prove says it runs the pull request's code.
func checkObjects() [][2]string {
	return [][2]string{
		{"s", "slop-strata"},
		{"c", "detest rules"},
		{"p", "detest prove, runs its tests"},
	}
}

func checkOf(k string) (CheckKind, bool) {
	switch k {
	case "s":
		return CheckSlop, true
	case "c":
		return CheckContext, true
	case "p":
		return CheckProve, true
	}

	return 0, false
}

// checkKey answers the Q chord. It never records itself for the repeat key, so
// a dot cannot run the pull request's tests again.
func (m *Model) checkKey(msg tea.KeyPressMsg) tea.Cmd {
	kind, ok := checkOf(msg.String())
	if !ok {
		m.say("no checker for "+msg.String()+"; "+hintLine(checkObjects()), false)

		return nil
	}

	if m.checking != "" {
		m.say(m.checking+" is still running", false)

		return nil
	}

	m.checking = checkName(kind)
	m.say("running "+m.checking+"…", false)

	run, ctx := m.checks, m.ctx
	req := CheckRequest{Kind: kind, Head: m.review.HeadSHA, Subject: m.about.Title, Paths: changedPaths(m.diff)}

	return func() tea.Msg { return checkedMsg{kind: kind, res: run(ctx, req)} }
}

// applyChecked appends a run to the review note, which never posts.
func (m *Model) applyChecked(msg checkedMsg) {
	name := checkName(msg.kind)
	m.checking = ""

	if msg.res.Skip != "" {
		m.say(name+": "+msg.res.Skip, false)

		return
	}

	section := "[" + name + "]\n" + msg.res.Text
	if m.review.Note != "" {
		section = m.review.Note + "\n\n" + section
	}

	m.review.Note = section
	m.folded.notes[reviewNote] = true

	word := name + " is in the review note, which stays local"
	if msg.res.Failed {
		word = name + " did not run clean; the review note has what it printed"
	}

	m.save(word)

	if msg.res.Failed && !m.failed {
		m.say(word, true)
	}
}

func changedPaths(d *diff.Diff) []string {
	out := make([]string, 0, len(d.Files))

	for i := range d.Files {
		f := &d.Files[i]

		p := f.NewPath
		if p == "" || p == "/dev/null" {
			p = f.OldPath
		}

		if p != "" && !strings.HasPrefix(p, "/dev/null") {
			out = append(out, p)
		}
	}

	return out
}
