package main_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kyleking/aragonite/ghcassette"

	"github.com/kyleking/second-look/internal/checkouts"
	"github.com/kyleking/second-look/internal/lookback"
)

type lookbackRepo struct {
	dir string
	sha map[string]string
}

// lookbackFixture is a repository that commits straight to main: a feature and
// a same-scope fix after it, a feature and the revert of it, a scope-less fix, and
// one commit by somebody else.
func lookbackFixture(t *testing.T) lookbackRepo {
	t.Helper()

	dir := t.TempDir()
	r := lookbackRepo{dir: dir, sha: map[string]string{}}
	now := time.Now().UTC()

	git := func(at time.Time, who string, args ...string) string {
		t.Helper()

		cmd := exec.CommandContext(t.Context(), "git", args...) // #nosec G204 -- constants from this function
		cmd.Dir = dir
		stamp := at.Format(time.RFC3339)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME="+who, "GIT_AUTHOR_EMAIL=test@example.com", "GIT_AUTHOR_DATE="+stamp,
			"GIT_COMMITTER_NAME="+who, "GIT_COMMITTER_EMAIL=test@example.com", "GIT_COMMITTER_DATE="+stamp)

		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}

		return strings.TrimSpace(string(out))
	}

	commit := func(name string, ago time.Duration, who, file string, msg ...string) {
		t.Helper()

		write(t, filepath.Join(dir, file), []byte(name+"\n"))
		git(now.Add(-ago), who, "add", file)

		args := make([]string, 0, 2+2*len(msg))
		args = append(args, "commit", "--quiet")

		for _, m := range msg {
			args = append(args, "-m", m)
		}

		git(now.Add(-ago), who, args...)
		r.sha[name] = git(now, who, "rev-parse", "HEAD")
	}

	const (
		day  = 24 * time.Hour
		kyle = "Kyle Test"
	)

	git(now, kyle, "init", "--quiet", "--initial-branch", "main")
	git(now, kyle, "remote", "add", "origin", "https://127.0.0.1:1/kyle/proj.git")

	commit("base", 10*day, kyle, "base.txt", "feat: start")
	commit("scan", 5*day, kyle, "scan.txt", "feat(radar): add scan")
	commit("empty", 4*day, kyle, "empty.txt", "fix(radar): handle empty")
	commit("sync", 3*day, kyle, "sync.txt", "feat(sync): add sync")
	commit("unsync", 2*day, kyle, "unsync.txt",
		`Revert "feat(sync): add sync"`, "This reverts commit "+r.sha["sync"]+".")
	commit("theirs", day, "Someone Else", "theirs.txt", "feat: not mine")
	commit("tweak", day/2, kyle, "tweak.txt", "fix: tweak")

	return r
}

// slopStrataStub answers every pair with a complete aftermath, and reports that
// the commit `scan` was reworked by two fixes, one of which git also found.
func slopStrataStub(t *testing.T, r lookbackRepo, dir, log string) {
	t.Helper()

	aftermath := func(reworked string) string {
		return `{"result":{"aftermath":{"days":7,"lines_added":1,"killed_7d":3,"killed":3,"follow_up_fix":true,` +
			`"window_complete":true,"reworked_by":[` + reworked + `]}}}`
	}

	rework := func(sha, subject string, killed int) string {
		return fmt.Sprintf(`{"sha":%q,"subject":%q,"kind":"fix","revert":false,"days_after":1,"killed":%d}`,
			sha, subject, killed)
	}

	script := fmt.Sprintf(`#!/bin/sh
echo invoked >> %q
while read base rev; do
  if [ "$rev" = %q ]; then
    echo '%s'
  else
    echo '%s'
  fi
done
`, log, r.sha["scan"],
		aftermath(rework(r.sha["empty"], "fix(radar): handle empty", 2)+","+rework(r.sha["tweak"], "fix: tweak", 1)),
		aftermath(""))

	path := filepath.Join(dir, "slop-strata")

	//nolint:gosec // a fixed shell snippet writing the stub, as AGENTS.local.md prescribes
	cmd := exec.CommandContext(t.Context(), "sh", "-c", `cat > "$1" && chmod 700 "$1"`, "sh", path)
	cmd.Stdin = strings.NewReader(script)

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("writing the slop-strata stub: %v\n%s", err, out)
	}
}

func lookbackCassette(t *testing.T, repo string, runs int) string {
	t.Helper()

	user := ghcassette.Interaction{
		Args: []string{"api", "user"}, Stdout: `{"login":"kyle","name":"Kyle Test","email":null}`,
	}
	fleet := ghcassette.Interaction{
		Args: []string{"repo-dashboard", "--cli", "-depth", checkouts.Depth},
		Stdout: fmt.Sprintf(`{"repos":[`+
			`{"path":%q,"branch":"main","remote":"kyle/proj","worktrees":[],"dirty":false},`+
			`{"path":"/nowhere/zzz","branch":"main","remote":"someone/zzz","worktrees":[],"dirty":false}]}`, repo),
	}

	c := ghcassette.Cassette{}
	for range runs {
		c.Interactions = append(c.Interactions, user, fleet)
	}

	path := filepath.Join(t.TempDir(), "lookback.golden")
	if err := ghcassette.Save(path, &c); err != nil {
		t.Fatalf("writing the cassette: %v", err)
	}

	return path
}

func ledgerFrom(t *testing.T, res result) lookback.Ledger {
	t.Helper()

	if res.code != 0 {
		t.Fatalf("lookback collect failed: %s%s", res.stdout, res.stderr)
	}

	var led lookback.Ledger
	if err := json.Unmarshal([]byte(res.stdout), &led); err != nil {
		t.Fatalf("reading the ledger: %v\n%s", err, res.stdout)
	}

	return led
}

// TestLookbackCollect runs collect over a repository that commits to main with
// a revert and a follow-up fix: first without slop-strata, then with it, then
// again to show that cached commits are not analyzed twice.
func TestLookbackCollect(t *testing.T) {
	t.Parallel()

	r := lookbackFixture(t)
	s := ghcassette.Replay(t, lookbackCassette(t, r.dir, 3))

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(t.TempDir(), "bin")
	log := filepath.Join(t.TempDir(), "slop-strata.log")

	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}

	var ghDir string

	for _, kv := range s.Env(t) {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			ghDir, _, _ = strings.Cut(p, string(os.PathListSeparator))
		}
	}

	env := []string{"PATH=" + ghDir + string(os.PathListSeparator) + bin}
	collect := func(args ...string) result {
		return runCLIEnv(t, s, t.TempDir(), env, append([]string{"lookback", "collect"}, args...)...)
	}

	bare := ledgerFrom(t, collect("--json"))
	assertLookbackCommits(t, &bare, r)

	if len(bare.Escapes) != 2 || !slices.ContainsFunc(bare.Notes, func(n string) bool {
		return strings.Contains(n, "slop-strata is not on PATH")
	}) {
		t.Errorf("without slop-strata: escapes %+v, notes %v; want the git two and a note", bare.Escapes, bare.Notes)
	}

	slopStrataStub(t, r, bin, log)

	scored := ledgerFrom(t, collect("--json"))
	assertScored(t, &scored, r)

	text := collect()
	if text.code != 0 || !strings.Contains(text.stdout, "revert by") ||
		!strings.Contains(text.stdout, "killed 3 in 7d") {
		t.Errorf("the text form: code %d\n%s%s", text.code, text.stdout, text.stderr)
	}

	s.RequireAllPlayed(t)

	calls, err := os.ReadFile(log) // #nosec G304 -- the stub's log in this test's directory
	if err != nil || strings.Count(string(calls), "invoked") != 1 {
		t.Errorf("slop-strata ran %q (err %v); the second collect should read every commit from the cache", calls, err)
	}
}

func assertLookbackCommits(t *testing.T, led *lookback.Ledger, r lookbackRepo) {
	t.Helper()

	got := make([]string, 0, len(led.Commits))

	for i := range led.Commits {
		got = append(got, led.Commits[i].Subject)
	}

	want := []string{
		"fix: tweak", `Revert "feat(sync): add sync"`, "feat(sync): add sync", "fix(radar): handle empty",
		"feat(radar): add scan",
	}
	if !slices.Equal(got, want) {
		t.Errorf("commits %q, want %q (the other author's commit is excluded)", got, want)
	}

	if led.Mode != lookback.ModeCommit || !slices.Equal(led.Repos, []string{"kyle/proj"}) {
		t.Errorf("mode %q repos %v: the other owner's repository should be skipped", led.Mode, led.Repos)
	}

	byRepo := map[string]string{}

	for i := range led.Escapes {
		byRepo[led.Escapes[i].Kind+":"+led.Escapes[i].Target] = led.Escapes[i].By
	}

	if byRepo[lookback.KindRevert+":"+r.sha["sync"]] != r.sha["unsync"] ||
		byRepo[lookback.KindFix+":"+r.sha["scan"]] != r.sha["empty"] {
		t.Errorf("git escapes %v: want the revert of sync and the same-scope fix of scan", byRepo)
	}
}

func assertScored(t *testing.T, led *lookback.Ledger, r lookbackRepo) {
	t.Helper()

	if len(led.Escapes) != 3 {
		t.Fatalf("notes %v escapes %+v: want the git two and the one only slop-strata found", led.Notes, led.Escapes)
	}

	var viaStrata []lookback.Escape

	for i := range led.Escapes {
		if led.Escapes[i].Source == lookback.SourceSlopStrata {
			viaStrata = append(viaStrata, led.Escapes[i])
		}
	}

	if len(viaStrata) != 1 || viaStrata[0].By != r.sha["tweak"] || viaStrata[0].Target != r.sha["scan"] {
		t.Errorf("slop-strata escapes %+v, want only tweak repairing scan (empty was already found by git)", viaStrata)
	}

	for i := range led.Commits {
		if led.Commits[i].Aftermath == nil || !led.Commits[i].Aftermath.WindowComplete {
			t.Errorf("%s has no aftermath", led.Commits[i].Subject)
		}
	}

	if slices.ContainsFunc(led.Notes, func(n string) bool { return strings.Contains(n, "not on PATH") }) {
		t.Errorf("notes %v still say slop-strata is missing", led.Notes)
	}
}
