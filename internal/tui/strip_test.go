package tui_test

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/order"
	"github.com/kyleking/second-look/internal/plan"
	"github.com/kyleking/second-look/internal/tui"
)

func TestShortestTail(t *testing.T) {
	t.Parallel()

	all := []string{
		"auth/index.ts", "ui/index.ts", "index.ts", "lib/util.ts",
		"a/x/index.go", "b/x/index.go", "c/y/index.go",
	}

	tests := []struct {
		path, want string
	}{
		{"auth/index.ts", "auth/index.ts"},
		{"ui/index.ts", "ui/index.ts"},
		{"index.ts", "index.ts"},
		{"lib/util.ts", "util.ts"},
		{"a/x/index.go", "a/x/index.go"},
		{"c/y/index.go", "y/index.go"},
	}

	for _, tc := range tests {
		if got := tui.ShortestTail(tc.path, all); got != tc.want {
			t.Errorf("%s is named %q, want %q", tc.path, got, tc.want)
		}
	}
}

func manyFiles(n int) string {
	var b strings.Builder

	for i := range n {
		dir := [...]string{"alpha", "beta", "gamma"}[i%3]
		fmt.Fprintf(&b, "diff --git a/%[1]s/f%[2]d.go b/%[1]s/f%[2]d.go\n--- a/%[1]s/f%[2]d.go\n"+
			"+++ b/%[1]s/f%[2]d.go\n@@ -1 +1 @@\n-old\n+new\n", dir, i)
	}

	return b.String()
}

func headerLine(m *tui.Model) string {
	return strings.Split(strings.TrimLeft(plain(m.Frame()), "\n"), "\n")[1]
}

// A file's segment is drawn heavy once its hunks are read, files inside one
// directory are told apart, and a diff too big for a segment each is drawn as
// its directories.
func TestTheStripFollowsWhatIsRead(t *testing.T) {
	t.Parallel()

	m := readable(t, patch)

	if got := headerLine(m); strings.Contains(got, "━") || !strings.Contains(got, "┊") {
		t.Errorf("an unread diff draws read segments, or no divider between its files: %q", got)
	}

	pressKey(t, m, 'j')
	press(t, m, tea.KeyPressMsg{Code: ' ', Text: " "})

	if got := headerLine(m); !strings.Contains(got, "━") {
		t.Errorf("a file whose hunks are read is not drawn read: %q", got)
	}
}

// The strip keeps its segments where they are as the cursor walks a file, and
// its mark moves left to right through the lit one.
func TestTheStripHoldsStillAsTheCursorMoves(t *testing.T) {
	t.Parallel()

	for _, size := range [][2]int{{80, 24}, {200, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			t.Parallel()

			m := readable(t, patch)
			resize(m, size[0], size[1])

			var segments string

			mark := -1

			for range 4 {
				press(t, m, tea.KeyPressMsg{Code: 'j', Text: "j"})

				line := []rune(headerLine(m))
				end := strings.LastIndexAny(string(line), "─━┊●")
				strip := []rune(string(line)[:end])
				at := slices.Index(strip, '●')

				if at < mark {
					t.Errorf("the mark moved back from %d to %d: %q", mark, at, string(line))
				}

				mark = at
				drawn := strings.ReplaceAll(string(strip), "●", "─")

				if segments != "" && drawn != segments {
					t.Errorf("the strip moved:\n%q\n%q", segments, drawn)
				}

				segments = drawn
			}

			if mark < 0 {
				t.Errorf("the strip draws no mark where the cursor stands: %q", headerLine(m))
			}
		})
	}
}

// A change small enough to tour opens on its chapters, whose names the rail
// carries and the strip beside it leaves out, and p gives the files back; one
// too big for the tour opens on the files, drawn as directories once there are
// too many for a segment each.
func TestTheStripCollapsesToDirectories(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		n       int
		toured  bool
		divider bool
	}{{9, true, true}, {130, false, false}} {
		m, _, _ := fixtureWith(t, manyFiles(tc.n))
		m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})

		if line := headerLine(m); tc.toured && (strings.Contains(line, "┊") || strings.Contains(line, "alpha")) {
			t.Errorf("%d files: the strip beside the rail repeats the chapters' names: %q", tc.n, line)
		}

		if tc.toured {
			pressKey(t, m, 'p')
		}

		line := headerLine(m)
		if got := strings.Contains(line, "┊"); got != tc.divider {
			t.Errorf("%d files: divider between files = %v: %q", tc.n, got, line)
		}

		for _, dir := range []string{"alpha", "beta", "gamma"} {
			if !strings.Contains(line, dir) {
				t.Errorf("%d files: no label for %s: %q", tc.n, dir, line)
			}
		}
	}
}

// manyDirs is one small file in each of n directories, so the tour draws a
// chapter per directory.
func manyDirs(n int) string {
	var b strings.Builder

	for i := range n {
		fmt.Fprintf(&b, "diff --git a/ch%02d/f.go b/ch%02d/f.go\n--- a/ch%02d/f.go\n+++ b/ch%02d/f.go\n"+
			"@@ -1 +1 @@\n-old\n+new\n", i, i, i, i)
	}

	return b.String()
}

// skewed is one big file among many one-line ones, so the one-line files
// are each given a single cell.
func skewed(small int) string {
	var b strings.Builder

	for i := range small {
		fmt.Fprintf(&b, "diff --git a/x/s%[1]d.go b/x/s%[1]d.go\n--- a/x/s%[1]d.go\n+++ b/x/s%[1]d.go\n"+
			"@@ -1 +1 @@\n-old\n+new\n", i)
	}

	b.WriteString("diff --git a/x/big.go b/x/big.go\n--- a/x/big.go\n+++ b/x/big.go\n@@ -0,0 +1,100 @@\n")

	for range 100 {
		b.WriteString("+line\n")
	}

	return b.String()
}

var collapsed = regexp.MustCompile(`\+\d+`)

// More chapters than the strip can name collapse into a "+N" group on each
// side of the cursor, which keeps the chapter under it and its neighbors
// named.
func TestTheStripCollapsesChaptersAwayFromTheCursor(t *testing.T) {
	t.Parallel()

	m, _, _ := fixtureWith(t, manyDirs(40))

	line := headerLine(m)
	if !strings.Contains(line, "ch00") || !strings.Contains(line, "●") {
		t.Errorf("the chapter the cursor opens on is not named and marked: %q", line)
	}

	if got := collapsed.FindAllString(line, -1); len(got) != 1 {
		t.Errorf("one side of the cursor is not collapsed into a +N group: %q", line)
	}

	if strings.Contains(line, "ch30") {
		t.Errorf("a chapter far from the cursor still draws its name: %q", line)
	}

	for range 20 {
		pressKey(t, m, 'n')
	}

	line = headerLine(m)
	if !strings.Contains(line, "ch20") || !strings.Contains(line, "●") {
		t.Errorf("the chapter the cursor moved to is not named and marked: %q", line)
	}

	if got := collapsed.FindAllString(line, -1); len(got) != 2 {
		t.Errorf("the chapters either side of the cursor are not collapsed: %q", line)
	}

	if strings.Contains(line, "ch00") || strings.Contains(line, "ch39") {
		t.Errorf("a chapter far from the cursor still draws its name: %q", line)
	}
}

// The file strip collapses the same way: directories away from the file under
// the cursor fold into a "+N" group beside the ones it names.
func TestTheFileStripCollapsesDirectoriesAwayFromTheCursor(t *testing.T) {
	t.Parallel()

	m, _, _ := fixtureWith(t, manyDirs(40))
	pressKey(t, m, 'p')

	line := headerLine(m)
	if !strings.Contains(line, "ch00") || !strings.Contains(line, "●") {
		t.Errorf("the directory the cursor opens in is not named and marked: %q", line)
	}

	if got := collapsed.FindAllString(line, -1); len(got) != 1 {
		t.Errorf("the directories past the cursor are not collapsed into a +N group: %q", line)
	}

	if strings.Contains(line, "ch30") {
		t.Errorf("a directory far from the cursor still draws its name: %q", line)
	}

	press(t, m, tea.KeyPressMsg{Code: 'G', Text: "G"})

	line = headerLine(m)
	if !strings.Contains(line, "ch39") || !strings.Contains(line, "●") {
		t.Errorf("the directory the cursor moved to is not named and marked: %q", line)
	}

	if got := collapsed.FindAllString(line, -1); len(got) != 1 {
		t.Errorf("the directories before the cursor are not collapsed into a +N group: %q", line)
	}

	if strings.Contains(line, "ch00") {
		t.Errorf("a directory far from the cursor still draws its name: %q", line)
	}
}

// A rail with more chapters than rows scrolls to keep the one under the
// cursor in frame, the way the outline's list does.
func TestTheRailFollowsTheChapterUnderTheCursor(t *testing.T) {
	t.Parallel()

	m, _, _ := fixtureWith(t, manyDirs(40))
	resize(m, 200, 30)

	for range 26 {
		pressKey(t, m, 'n')
	}

	frame := plain(m.Frame())
	if !regexp.MustCompile(`(?m)^ *▌ \S+ ch\d\d`).MatchString(frame) {
		t.Errorf("the chapter under the cursor is not marked in the rail:\n%s", frame)
	}

	if strings.Contains(frame, "ch00") {
		t.Errorf("the rail still opens on the first chapter: %q", frame)
	}
}

// The mark stands in the strip on the opening frame and after the cursor
// moves, even where the file under it is given one cell.
func TestTheStripMarksTheCursorAtEveryWidth(t *testing.T) {
	t.Parallel()

	for _, width := range []int{80, 96, 100, 104, 120} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			t.Parallel()

			m, _, _ := fixtureWith(t, skewed(30))
			resize(m, width, 30)
			pressKey(t, m, 'p')

			if line := headerLine(m); !strings.Contains(line, "●") {
				t.Errorf("no mark on the opening frame: %q", line)
			}

			for range 90 {
				pressKey(t, m, 'j')

				if line := headerLine(m); !strings.Contains(line, "●") {
					t.Errorf("no mark after moving: %q", line)
				}
			}
		})
	}
}

// TestTheStripTellsAShapeFromACommit is the dogfood report's four entries for three revisions: the
// same edit in seven files, gathered out of one commit, was named for that commit first, and cut to
// sixteen columns it read as the commit again. It is named for the edit at every width.
func TestTheStripTellsAShapeFromACommit(t *testing.T) {
	t.Parallel()

	const files = 7

	var b strings.Builder

	knob := make([]order.Ref, 0, files)

	for i := range files {
		fmt.Fprintf(&b, "diff --git a/cache/f%[1]d.go b/cache/f%[1]d.go\n--- a/cache/f%[1]d.go\n"+
			"+++ b/cache/f%[1]d.go\n@@ -1,2 +1,3 @@\n package cache\n+// TTL knob added\n \n", i)
		knob = append(knob, order.Ref{Path: fmt.Sprintf("cache/f%d.go", i)})
	}

	b.WriteString("diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n" +
		"@@ -1 +1,2 @@\n # cache\n+docs\n")

	list := []plan.Commit{
		{ID: "a1", Subject: "feat(cache): ttl knob", Hunks: knob},
		{ID: "b2", Subject: "docs: readme", Hunks: []order.Ref{{Path: "README.md"}}},
	}

	for _, width := range []int{100, 140} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			t.Parallel()

			m, _, _ := modelFor(t, &artifact.Review{
				Version: artifact.SchemaVersion, Owner: "kyleking", Repo: "jj-diff", Number: 42,
				HeadSHA: "a1b2c3d", Event: artifact.EventComment,
			}, b.String(), tui.WithCommits(list, ""))
			m.Update(tea.WindowSizeMsg{Width: width, Height: 30})

			line := headerLine(m)
			if !strings.Contains(line, "same edit ×7") {
				t.Fatalf("the strip does not name the shape for its edit: %q", line)
			}

			if n := strings.Count(line, "feat(cache)"); n > 1 {
				t.Errorf("the strip names the commit %d times: %q", n, line)
			}
		})
	}
}
