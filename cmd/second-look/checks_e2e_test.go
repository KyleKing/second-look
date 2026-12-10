package main_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kyleking/aragonite/ghcassette"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/stub"
)

const stubbedBase = "b45e0000000000000000000000000000000000ba"

// checkerEnv puts stand-ins for slop-strata and detest ahead of everything on a
// PATH that holds nothing else of the machine's, so the real ones can never
// run. A tool with no script is absent. Every call is appended to the returned
// log, which does not exist until one is made.
func checkerEnv(t *testing.T, s *ghcassette.Session, scripts map[string]string) (string, string) {
	t.Helper()

	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "calls.log")

	for name, body := range scripts {
		stub.Write(t, filepath.Join(bin, name),
			fmt.Sprintf("#!/bin/sh\necho \"%s $* @ $(pwd)\" >> %q\n%s\n", name, log, body))
	}

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	path := strings.Join([]string{bin, filepath.Dir(s.GH()), filepath.Dir(git), "/usr/bin", "/bin"}, ":")

	return "PATH=" + path, log
}

func calls(t *testing.T, log string) []string {
	t.Helper()

	raw, err := os.ReadFile(log) // #nosec G304 -- a path this test made
	if os.IsNotExist(err) {
		return nil
	}

	if err != nil {
		t.Fatal(err)
	}

	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// withMergeBase answers the merge base a checker asks the forge for, once per
// run the test makes.
func withMergeBase(t *testing.T, path string, runs int) string {
	t.Helper()

	c, err := ghcassette.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	for range runs {
		c.Interactions = append(c.Interactions, ghcassette.Interaction{
			Args:   []string{"api", "repos/KyleKing/second-look/pulls/2", "--jq", ".merge_base_sha"},
			Stdout: stubbedBase + "\n",
		})
	}

	out := filepath.Join(t.TempDir(), "with-base.golden")
	if err := ghcassette.Save(out, c); err != nil {
		t.Fatal(err)
	}

	return out
}

func footerHas(want string) func([]string) bool {
	return func(frame []string) bool { return strings.Contains(strings.Join(frame, "\n"), want) }
}

// Q asks for a checker and the answer lands in the review note, which never
// posts. Opening the review runs none of them, and prove, which runs the
// change's own tests, is a second key of its own.
func TestChecks_AppendToTheNoteOnlyWhenAsked(t *testing.T) {
	t.Parallel()

	dir, sha := scratchRepo(t, headBranch)
	s := ghcassette.Replay(t, withMergeBase(t, withCommits(t, openCassette(t, sha)), 2))
	seedReview(t, dir, sha)

	if err := os.Mkdir(filepath.Join(dir, ".detest"), 0o750); err != nil {
		t.Fatal(err)
	}

	path, log := checkerEnv(t, s, map[string]string{
		"slop-strata": `echo "erosion 0.10 -> 0.11, one function over CC 10"`,
		"detest": `case "$1" in
context) echo "rule go-wrap applies to sample.go";;
prove) echo "verdict: proven";;
esac`,
	})

	before, err := artifact.Load(artifact.Path(stored(t, dir), 2))
	if err != nil {
		t.Fatal(err)
	}

	sc := openReview(t, s, dir, path, "2")
	sc.await("testdata/fixture/sample.go")

	if got := calls(t, log); got != nil {
		t.Fatalf("opening the review ran %v", got)
	}

	sc.press("Qs")
	sc.awaitFrame("the slop reading filed", footerHas("slop-strata change is in the review note"))
	sc.press("Qc")
	sc.awaitFrame("the rules filed", footerHas("detest context is in the review note"))

	if got := calls(t, log); len(got) != 2 {
		t.Fatalf("before the prove key the checkers ran %v, want slop-strata and detest context only", got)
	}

	sc.press("Qp")
	sc.awaitFrame("the proof filed", footerHas("detest prove is in the review note"))
	sc.press("q")

	if code := sc.wait(); code != 0 {
		t.Fatalf("the screen exited %d:\n%s", code, sc.text())
	}

	after, err := artifact.Load(artifact.Path(stored(t, dir), 2))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"[slop-strata change]", "erosion 0.10 -> 0.11",
		"[detest context]", "rule go-wrap applies to sample.go",
		"[detest prove]", "verdict: proven",
	} {
		if !strings.Contains(after.Note, want) {
			t.Errorf("the review note lacks %q:\n%s", want, after.Note)
		}
	}

	if after.Body != before.Body {
		t.Errorf("a checker changed the body, which posts:\n%s", after.Body)
	}

	got := calls(t, log)
	if len(got) != 3 || !strings.HasPrefix(got[0], "slop-strata change --rev "+sha+" --base "+stubbedBase) ||
		!strings.HasPrefix(got[1], "detest context -- ") || !strings.Contains(got[1], "sample.go") ||
		!strings.HasPrefix(got[2], "detest prove -head "+sha+" -base "+stubbedBase) {
		t.Errorf("the checkers were run as:\n%s", strings.Join(got, "\n"))
	}
}

// A checker that is not installed, one that fails, and a repository detest has
// no rules for are each said as what they are: none reads as a clean change.
func TestChecks_ReportWhatDidNotRun(t *testing.T) {
	t.Parallel()

	dir, sha := scratchRepo(t, headBranch)
	s := ghcassette.Replay(t, withMergeBase(t, withCommits(t, openCassette(t, sha)), 2))
	seedReview(t, dir, sha)

	path, log := checkerEnv(t, s, map[string]string{
		"detest": `echo "tests did not build" >&2; exit 3`,
	})

	sc := openReview(t, s, dir, path, "2")
	sc.await("testdata/fixture/sample.go")

	sc.press("Qc")
	sc.awaitFrame("no rules to apply", footerHas("no .detest/"))

	sc.press("Qs")
	sc.awaitFrame("the missing binary", footerHas("slop-strata change did not run clean"))

	sc.press("Qp")
	sc.awaitFrame("the failed run", footerHas("detest prove did not run clean"))
	sc.press("q")

	if code := sc.wait(); code != 0 {
		t.Fatalf("the screen exited %d:\n%s", code, sc.text())
	}

	after, err := artifact.Load(artifact.Path(stored(t, dir), 2))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"not run: slop-strata is not on the PATH, so nothing was checked",
		"failed: exit status 3", "tests did not build",
	} {
		if !strings.Contains(after.Note, want) {
			t.Errorf("the review note lacks %q:\n%s", want, after.Note)
		}
	}

	if strings.Contains(after.Note, "[detest context]") {
		t.Errorf("a run that never started was filed:\n%s", after.Note)
	}

	if got := calls(t, log); len(got) != 1 || !strings.HasPrefix(got[0], "detest prove") {
		t.Errorf("detest ran as %v, want prove alone", got)
	}
}

// Staging a review, which is all a prefetch does, never runs a checker.
func TestChecks_StagingRunsNone(t *testing.T) {
	t.Parallel()

	dir, sha := scratchRepo(t, headBranch)
	s := ghcassette.Replay(t, openCassette(t, sha))
	seedReview(t, dir, sha)

	path, log := checkerEnv(t, s, map[string]string{
		"slop-strata": "echo ran",
		"detest":      "echo ran",
	})

	if res := runCLIEnv(t, s, dir, []string{path}, "get", "2"); res.code != 0 {
		t.Fatalf("get failed: %s%s", res.stdout, res.stderr)
	}

	if got := calls(t, log); got != nil {
		t.Errorf("staging ran %v", got)
	}
}
