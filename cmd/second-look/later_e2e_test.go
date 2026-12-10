package main_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kyleking/aragonite/ghcassette"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/later"
)

// laterFile is the follow-up list in the state directory a run in dir uses.
func laterFile(t *testing.T, dir string) string {
	t.Helper()

	home := filepath.Dir(filepath.Dir(filepath.Dir(stored(t, dir))))

	return filepath.Join(home, "later.toml")
}

func frameHas(want ...string) func([]string) bool {
	return func(frame []string) bool {
		text := strings.Join(frame, "\n")

		for _, w := range want {
			if !strings.Contains(text, w) {
				return false
			}
		}

		return true
	}
}

// J sets the comment under the cursor aside: the entry is on disk before
// anything else happens, another state takes it back, and the review then posts
// without the comment and without being blocked by it. The list outlives the
// post, and the CLI reads it and clears an entry.
func TestReviewScreenSetsACommentAsideForLater(t *testing.T) {
	t.Parallel()

	dir, sha := scratchRepo(t, headBranch)
	cassette := reviewCassette(t, sha)
	s := ghcassette.Replay(t, cassette)
	seedReview(t, dir, sha)

	sc := openReview(t, s, dir, "2")
	sc.await("testdata/fixture/sample.go")
	sc.await("? help")

	sc.press("P")
	sc.await("still draft")
	sc.press("mJ")
	sc.awaitFrame("the comment set later", frameHas("◔ later", "hand-rolled-split is later"))

	if _, err := os.Stat(laterFile(t, dir)); err != nil {
		t.Fatalf("setting later wrote no entry: %v", err)
	}

	sc.press("mr")
	sc.awaitFrame("the comment ready again", frameHas("hand-rolled-split is ready"))

	if entries := readLater(t, dir); len(entries) != 0 {
		t.Fatalf("ruling another way left %d entries behind", len(entries))
	}

	sc.press("J")
	sc.awaitFrame("the comment set later", frameHas("hand-rolled-split is later"))

	sc.press("P")
	sc.press("c")
	sc.await("posted 3 comments")
	sc.awaitRecorded(s, cassette)
	sc.press("q")

	if code := sc.wait(); code != 0 {
		t.Fatalf("the screen exited %d:\n%s", code, sc.text())
	}

	entries := readLater(t, dir)
	if len(entries) != 1 || entries[0].Comment != "hand-rolled-split" ||
		entries[0].Path != "testdata/fixture/sample.go" || entries[0].Line != 40 || entries[0].Note == "" ||
		entries[0].Anchor == "" || entries[0].Body == "" {
		t.Fatalf("the list after the post = %+v, want the comment set aside, whole", entries)
	}

	if _, err := os.Stat(artifact.Path(stored(t, dir), 2)); !os.IsNotExist(err) {
		t.Error("a later comment kept the review from posting")
	}

	requireLaterCLI(t, dir, &entries[0])
}

func requireLaterCLI(t *testing.T, dir string, entry *later.Entry) {
	t.Helper()

	offline := ghcassette.Replay(t, derive(t, "no-calls", func(c *ghcassette.Cassette) { c.Interactions = nil }))

	if res := runCLI(t, offline, dir, "later"); res.code != 0 || !strings.Contains(res.stdout, entry.ID) {
		t.Errorf("later did not list %s: code %d\n%s%s", entry.ID, res.code, res.stdout, res.stderr)
	}

	if res := runCLI(t, offline, dir, "later", "done", entry.ID); res.code != 0 {
		t.Fatalf("later done failed: %s%s", res.stdout, res.stderr)
	}

	if res := runCLI(t, offline, dir, "later", "done", entry.ID); res.code == 0 {
		t.Error("clearing an entry twice passed, so a mistyped id would read as done")
	}

	if res := runCLI(t, offline, dir, "later", "--json"); strings.TrimSpace(res.stdout) != "[]" {
		t.Errorf("the cleared list = %q", res.stdout)
	}
}

func readLater(t *testing.T, dir string) []later.Entry {
	t.Helper()

	res := runCLI(t, ghcassette.Replay(t, derive(t, "no-calls", func(c *ghcassette.Cassette) {
		c.Interactions = nil
	})), dir, "later", "--json")
	if res.code != 0 {
		t.Fatalf("later --json failed: %s%s", res.stdout, res.stderr)
	}

	var entries []later.Entry
	if err := json.Unmarshal([]byte(res.stdout), &entries); err != nil {
		t.Fatalf("reading the list: %v\n%s", err, res.stdout)
	}

	return entries
}
