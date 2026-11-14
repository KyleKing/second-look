package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/kyleking/aragonite/diff"
	"github.com/kyleking/aragonite/highlight"
)

// longGo is a new Go file of n lines, long enough past lexAsyncLines that its
// grammar is read off the input goroutine.
func longGo(path string, n int) string {
	var b strings.Builder

	fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n",
		path, path, path, n)
	b.WriteString("+package pkg\n")

	for i := 1; i < n; i++ {
		fmt.Fprintf(&b, "+var v%d = \"a string\" // a comment\n", i)
	}

	return b.String()
}

// A long file's first frame draws without waiting on its grammar, the lex
// runs as a command, and its answer is what the next frame draws with.
func TestSpansFor_LongFileLexesBehindTheFrame(t *testing.T) {
	t.Parallel()

	const path = "pkg/long.go"

	m := model(t, longGo(path, 2*lexAsyncLines), nil)
	r := m.screen.rows[firstCode(t, m)]
	// Opening started a lex that may already have landed, so start over cold.
	m.lexed, m.lexing = highlight.NewCache(m.diff), map[string]bool{}

	if spans := m.spansFor(r, r.line); spans != nil || !m.lexWanted[path] {
		t.Fatalf("before the lex lands: spans %v, wanted %v; want none, asked for", spans, m.lexWanted[path])
	}

	_ = m.Frame()

	if _, ready := m.lexed.Peek(path, r.line); ready {
		t.Fatal("a frame lexed the long file where it was drawn")
	}

	m.Update(m.lexAhead()())

	if spans := m.spansFor(r, r.line); len(spans) == 0 || m.lexing[path] {
		t.Errorf("after the lex lands: spans %v, lexing %v; want the grammar's, done", spans, m.lexing[path])
	}
}

// The lex starts behind the frame from whichever Update moved the screen, once
// per file, and an answer for a diff the screen has since replaced is dropped.
func TestLexAhead_OncePerFileAndDropsAStaleAnswer(t *testing.T) {
	t.Parallel()

	const path = "pkg/long.go"

	m := model(t, longGo(path, 2*lexAsyncLines), nil)
	if !m.lexing[path] {
		t.Fatal("opening the screen did not start lexing the file it shows")
	}

	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})

	if m.lexAhead() != nil {
		t.Error("asking again started a lex already in flight")
	}

	old := m.lexed
	m.lexed = highlight.NewCache(diff.Parse([]byte(longGo(path, 2*lexAsyncLines))))
	m.Update(lexedMsg{cache: old, path: path})

	if !m.lexing[path] {
		t.Error("an answer for a replaced diff cleared the new one's lex in flight")
	}
}

// A short file is still lexed where it is drawn, so its first frame is never
// plain.
func TestSpansFor_ShortFileLexesInTheFrame(t *testing.T) {
	t.Parallel()

	m := model(t, onePatch, nil)
	r := m.screen.rows[firstCode(t, m)]

	if spans := m.spansFor(r, r.line); spans == nil {
		t.Error("a short file drew without its grammar")
	}
}

func firstCode(t *testing.T, m *Model) int {
	t.Helper()

	for i := range m.screen.rows {
		if r := &m.screen.rows[i]; r.kind == rowCode && strings.TrimSpace(r.line.Text) != "" {
			return i
		}
	}

	t.Fatal("no code row")

	return -1
}
