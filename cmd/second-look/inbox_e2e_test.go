package main_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kyleking/aragonite/diff"
	"github.com/kyleking/aragonite/ghcassette"
	"github.com/kyleking/aragonite/seen"

	main "github.com/kyleking/second-look/cmd/second-look"
	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/checkouts"
	"github.com/kyleking/second-look/internal/inbox"
	"github.com/kyleking/second-look/internal/labels"
	"github.com/kyleking/second-look/internal/stub"
)

// The inbox is four gh searches and the one batched read that sorts their rows
// into lanes, and nothing local, so this is the one test in this package that
// runs outside a checkout.
//
// Its cassette is the only one here that is written rather than recorded. A
// real recording of these searches carries private repository names, the
// usernames of everyone whose pull requests are waiting, and their titles, and
// none of that belongs in a public repository. The arguments are the ones a
// real run made and the answers are gh's own shape with invented content, which
// is what this test needs and nothing more.
//
// GHCASSETTE_RECORD=1 would overwrite it with real data. Do not.
func TestInbox(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	s := ghcassette.Replay(t, inboxCassettePath(t))

	res := runCLI(t, s, dir, "inbox")
	if res.code != 0 {
		t.Fatalf("inbox failed: %s%s", res.stdout, res.stderr)
	}

	for _, want := range []string{
		"ready to merge", "back to you", "in progress", "to review", "waiting on others", "merged",
		"only you", "+ 2", "approved, checks passing", "2 new comments", "pushed since your review",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("the %q bucket is missing:\n%s", want, res.stdout)
		}
	}

	s.RequireAllPlayed(t)
}

// Whatever reviews a queue in turn reads the piped shape, so it has to arrive in
// the order the screen draws and carry the size the screen shows. Without
// both, a driver re-fetches every diff to learn how big a row is and works
// through them by recency. It also carries what the human view
// trims: the lane each row belongs to on its own, and where it sits in a stack.
func TestInboxJSONCarriesTheSizeAndTheTriageOrder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	s := ghcassette.Replay(t, inboxCassettePath(t))

	// The review staged and measured here already is underway, which is what puts
	// its pull request in the in progress lane ahead of the new asks.
	const sha = "aa11bb22cc33dd44ee55ff6677889900aabbccdd"

	root := storeFor(t, testHome(t, dir), "kyleking", "gh-sweep")
	staged := fmt.Sprintf("version = 1\nhost = 'github.com'\nowner = 'kyleking'\n"+
		"repo = 'gh-sweep'\nnumber = 102\nhead_sha = '%s'\n"+
		"[[comment]]\nid = 'c1'\npath = 'a.go'\nline = 3\nside = 'RIGHT'\n"+
		"status = 'ready'\nseverity = 'nit'\nbody = 'name it'\n", sha)

	write(t, artifact.Path(root, 102), []byte(staged))

	if err := artifact.SaveSize(root, sha, artifact.Size{Added: 12, Removed: 3}); err != nil {
		t.Fatalf("seeding the size: %v", err)
	}

	// Two reviews with nothing staged: one read partway, one only fetched ahead.
	stageEmpty(t, testHome(t, dir), 104, true)
	stageEmpty(t, testHome(t, dir), 105, false)

	res := runCLI(t, s, dir, "inbox", "--json")
	if res.code != 0 {
		t.Fatalf("inbox --json failed: %s%s", res.stdout, res.stderr)
	}

	var buckets []struct {
		Bucket string `json:"bucket"`
		Items  []struct {
			Repository string `json:"repository"`
			Number     int    `json:"number"`
			Reviewed   bool   `json:"reviewed"`
			Who        string `json:"who"`
			Added      int    `json:"added"`
			Removed    int    `json:"removed"`
			Ready      int    `json:"ready"`
		} `json:"items"`
	}

	if err := json.Unmarshal([]byte(res.stdout), &buckets); err != nil {
		t.Fatalf("reading the queue: %v\n%s", err, res.stdout)
	}

	requireStackDrawnBottomFirst(t, res.stdout)
	requireStartedByReading(t, res.stdout)

	var lane int

	for i := range buckets {
		if buckets[i].Bucket == "in progress" {
			lane = i
		}
	}

	if len(buckets[lane].Items) == 0 {
		t.Fatalf("the lane is empty, so nothing here is exercised:\n%s", res.stdout)
	}

	first := buckets[lane].Items[0]
	if first.Repository != "kyleking/gh-sweep" || first.Number != 102 {
		t.Errorf("the bucket leads with %s#%d, want the review already staged here",
			first.Repository, first.Number)
	}

	if first.Who != "only you" {
		t.Errorf("the row says %q is waiting on it, want the one human asked", first.Who)
	}

	if !first.Reviewed || first.Added != 12 || first.Removed != 3 {
		t.Errorf("the row carries %+v, want the size read off disk", first)
	}

	// What the review already holds is what says how far the last sitting got,
	// and the screen draws it beside the row.
	if first.Ready != 1 {
		t.Errorf("the row carries %d ready comment(s), want the one staged here", first.Ready)
	}
}

// stageEmpty stages a review of kyleking/aragonite holding no comments, with
// its one hunk marked read where read says so.
func stageEmpty(t *testing.T, home string, number int, read bool) {
	t.Helper()

	patch := []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n")

	sha := fmt.Sprintf("%040d", number)
	root := storeFor(t, home, "kyleking", "aragonite")
	write(t, artifact.Path(root, number), []byte(fmt.Sprintf("version = 1\nhost = 'github.com'\n"+
		"owner = 'kyleking'\nrepo = 'aragonite'\nnumber = %d\nhead_sha = '%s'\n", number, sha)))

	if err := artifact.SaveDiff(root, sha, patch); err != nil {
		t.Fatalf("seeding the diff: %v", err)
	}

	if !read {
		return
	}

	set, live := seen.New(), seen.Hunks(diff.Parse(patch))
	set.Mark(true, live[0].ID)

	if err := seen.Save(artifact.SeenPath(root, number), set, live); err != nil {
		t.Fatalf("seeding the read mark: %v", err)
	}
}

// requireStartedByReading holds a review with a hunk read to counting as
// started, and one only fetched ahead to not.
func requireStartedByReading(t *testing.T, stdout string) {
	t.Helper()

	var buckets []struct {
		Items []struct {
			Number  int  `json:"number"`
			Started bool `json:"started"`
		} `json:"items"`
	}

	if err := json.Unmarshal([]byte(stdout), &buckets); err != nil {
		t.Fatalf("reading the queue: %v", err)
	}

	got := map[int]bool{}

	for _, b := range buckets {
		for _, it := range b.Items {
			got[it.Number] = it.Started
		}
	}

	if !got[102] || !got[104] || got[105] {
		t.Errorf("started is %v, want the commented and the read review only", got)
	}
}

// requireStackDrawnBottomFirst holds the piped queue to drawing a stack in the
// lane of its most urgent member, bottom first, with each row still saying
// which lane it belongs to on its own.
func requireStackDrawnBottomFirst(t *testing.T, stdout string) {
	t.Helper()

	var buckets []struct {
		Bucket string `json:"bucket"`
		Items  []struct {
			Number int         `json:"number"`
			Lane   string      `json:"lane"`
			Stack  inbox.Stack `json:"stack"`
		} `json:"items"`
	}

	if err := json.Unmarshal([]byte(stdout), &buckets); err != nil {
		t.Fatalf("reading the queue: %v", err)
	}

	var stacked []string

	for _, b := range buckets {
		for _, it := range b.Items {
			if it.Stack.Size > 0 {
				stacked = append(stacked, fmt.Sprintf("%s/%d@%s:%s/%d",
					b.Bucket, it.Number, it.Lane, it.Stack.ID, it.Stack.Position))
			}
		}
	}

	// 104 is partly read, so it is underway and carries its stack into that lane.
	want := []string{
		"in progress/104@in progress:kyleking/aragonite#104/1", "in progress/105@to review:kyleking/aragonite#104/2",
	}
	if !slices.Equal(stacked, want) {
		t.Errorf("the stack is %q, want %q", stacked, want)
	}
}

// Coming back from a review re-reads only the pull request it was opened on:
// a review that posted took its file with it, so the row stops counting as
// started on the spot rather than after the next search, and the size the
// sitting already paid for survives the re-read. Not parallel: the store the
// screen reads is under HOME.
func TestInboxResumeRereadsTheOpenedRow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	const (
		key   = "acme/widget#7"
		other = "acme/widget#9"
	)

	items := []inbox.PullRequest{{ID: "PR_one", Repository: "acme/widget", Number: 7}}
	known := map[string]inbox.Known{
		key:   {Reviewed: true, Draft: 2},
		other: {Reviewed: true, Draft: 1},
	}
	sizes := artifact.Sizes{
		key: {Size: artifact.Size{Added: 10, Removed: 2}},
	}

	got, fetching := main.ResumedInbox(items, known, sizes, key)

	if got[key].Reviewed || got[key].Holds() {
		t.Errorf("a review that posted still reads as staged: %+v", got[key])
	}
	if got[key].Added != 10 || got[key].Removed != 2 {
		t.Errorf("the sitting's size did not survive the re-read: %+v", got[key])
	}
	if got[other].Draft != 1 {
		t.Errorf("a row nobody opened was re-read: %+v", got[other])
	}
	if !fetching {
		t.Error("no facts read went out for the opened row")
	}

	// A review still staged after the sitting picks its counts back up.
	root := storeFor(t, home, "acme", "widget")
	write(t, artifact.Path(root, 7), []byte("version = 1\nhost = 'github.com'\n"+
		"owner = 'acme'\nrepo = 'widget'\nnumber = 7\nhead_sha = '"+fixtureHeadSHA+"'\n"+
		"[[comment]]\nid = 'c1'\npath = 'a.go'\nline = 3\nside = 'RIGHT'\n"+
		"status = 'ready'\nbody = 'name it'\n"))

	got, _ = main.ResumedInbox(items, known, sizes, key)

	if !got[key].Reviewed || got[key].Ready != 1 {
		t.Errorf("the staged review's comments did not come back: %+v", got[key])
	}
}

// TestInboxScreenOpensAReviewWithNoClone is the queue doing what a dashboard is
// for: enter on a row opens the review, and the row it lands on is a repository
// this laptop has no clone of, so opening it costs the two API reads and
// nothing else.
func TestInboxScreenOpensAReviewWithNoClone(t *testing.T) {
	t.Parallel()

	home := quietHome(t)
	cassette := inboxThenReview(t)
	s := ghcassette.Replay(t, cassette)

	sc := openReview(t, s, t.TempDir(), "HOME="+home, "XDG_CONFIG_HOME="+home+"/.config", "inbox")
	sc.await("to review")
	sc.await("aragonite#100")

	// The queue is ordered for triage rather than by the order the searches
	// answered, so the row is named rather than assumed to be the first.
	sc.press("/aragonite#100")
	sc.press("\r")
	sc.press("\r")
	sc.await("no local clone")
	// The review reads its commits behind its first frame, so leaving on that
	// frame can strand the read; the queue's own searches are long answered.
	sc.awaitRecorded(s, cassette)

	// The palette is Ink whatever the terminal is, so nothing asks for the
	// background, and a query against the program's own reader would deadlock.
	if n := strings.Count(sc.raw(), "\x1b]11;?"); n != 0 {
		t.Errorf("the terminal was asked its background color %d times, want never", n)
	}

	// Leaving the review comes back to the queue rather than ending the
	// session, which is what makes twenty-five reviews one sitting. It is the
	// same queue: the filter it was narrowed to is still on, and the cassette
	// holds one round of searches, so nothing was looked up again.
	at := sc.mark()

	sc.press("q")
	sc.awaitFrom(at, "showing 1 of")

	sc.press("q")
	sc.wait()

	s.RequireAllPlayed(t)
}

// inboxCassette is the written searches plus the batched read of reviews. Its
// arguments come from inbox.FactsArgs and the ids the searches carry, so the
// call it answers is the call the queue makes, and the reply is the one fixture
// of that shape.
func inboxCassette(t *testing.T) *ghcassette.Cassette {
	t.Helper()

	c := load(t, "inbox")

	var ids []string

	for _, in := range c.Interactions {
		if slices.Contains(in.Args, "--merged") {
			continue
		}

		var rows []struct {
			ID string `json:"id"`
		}

		if err := json.Unmarshal([]byte(in.Stdout), &rows); err != nil {
			t.Fatalf("reading a search answer: %v", err)
		}

		for _, r := range rows {
			ids = append(ids, r.ID)
		}
	}

	body, err := os.ReadFile(filepath.Join("..", "..", "internal", "inbox", "testdata", "facts.json"))
	if err != nil {
		t.Fatalf("reading the facts fixture: %v", err)
	}

	c.Interactions = append(c.Interactions, ghcassette.Interaction{Args: inbox.FactsArgs(ids), Stdout: string(body)})

	return c
}

func inboxCassettePath(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "inbox.golden")
	if err := ghcassette.Save(path, inboxCassette(t)); err != nil {
		t.Fatalf("writing the derived cassette: %v", err)
	}

	return path
}

// onScreen is the inbox recording plus the one call the screen makes and the
// listing does not: before measuring anything the queue reads what is left of the
// hourly allowance, and that read is free.
func onScreen(t *testing.T) *ghcassette.Cassette {
	t.Helper()

	c := inboxCassette(t)
	c.Interactions = append(c.Interactions, ghcassette.Interaction{
		Args: []string{"api", "rate_limit"},
		Stdout: `{"resources":{"core":{"limit":5000,"remaining":4900,"reset":1788400000},` +
			`"graphql":{"limit":5000,"remaining":5000,"reset":1788400000},` +
			`"search":{"limit":30,"remaining":30,"reset":1788400000}}}`,
	})

	return c
}

// inboxThenReview is the three searches, then what opening the first row costs,
// addressed to the pull request that row names.
func inboxThenReview(t *testing.T) string {
	t.Helper()

	c := onScreen(t)
	recorded := load(t, "post-review")

	opening := make([]ghcassette.Interaction, 0, reads+1)
	opening = append(opening, recorded.Interactions[:reads]...)
	opening = append(opening, threadInteraction(t)...)

	for i := range opening {
		c.Interactions = append(c.Interactions, addressed(opening[i], "kyleking/aragonite", 100))
	}

	path := filepath.Join(t.TempDir(), "inbox-review.golden")
	if err := ghcassette.Save(path, c); err != nil {
		t.Fatalf("writing the derived cassette: %v", err)
	}

	return path
}

// TestInboxScreenChecksOutThenOpensTheReview is C on a row whose repository is
// already cloned here: the screen gives the terminal back, the checkout's own
// progress is written into it, and a checkout that lands opens the review it
// moved for rather than dropping back to the list.
//
// The clone stands on the pull request head from the start, which is the only
// way a cassette can make the move land: gh is replayed but git is not, so the
// head check after a checkout has to be real.
func TestInboxScreenChecksOutThenOpensTheReview(t *testing.T) {
	t.Parallel()

	home := quietHome(t)
	clone, sha := scratchRepo(t, headBranch)
	cassette := inboxThenCheckout(t, clone, sha)
	s := ghcassette.Replay(t, cassette)

	sc := openReview(t, s, t.TempDir(),
		"HOME="+home, "XDG_CONFIG_HOME="+home+"/.config", "XDG_CACHE_HOME="+home+"/.cache", "inbox")
	sc.await("to review")
	sc.await("second-look#101")

	sc.press("/second-look#101")
	sc.press("\r")
	sc.press("C")

	// While the terminal is handed over, what a silent checkout used to cost
	// is written: the note naming what is happening and the gh calls behind it.
	sc.await("looking for checkouts of kyleking/second-look")
	sc.await("gh pr view 101")
	sc.await("leased " + clone)
	sc.await("testdata/fixture/sample.go")
	sc.awaitRecorded(s, cassette)

	// Leaving the review returns to the same queue, its filter still on.
	at := sc.mark()

	sc.press("q")
	sc.awaitFrom(at, "showing 1 of")

	sc.press("q")
	sc.wait()

	s.RequireAllPlayed(t)
}

// inboxThenCheckout is the queue's own cost plus what C on the fixture row
// spends: the pull request's branch so the dashboard's clones can be ranked,
// the dashboard itself, the reads preparing the review costs inside the clone,
// and the head check and commit list an attached review screen makes once it
// is open. The row is the one pull request the searches address to
// kyleking/second-look, the repository the scratch remote names, and the clone
// stands on the head the cassette reports.
func inboxThenCheckout(t *testing.T, clone, sha string) string {
	t.Helper()

	c := onScreen(t)
	recorded := load(t, "post-review")

	// inside is the recorded call made from the clone, where gh names the
	// repository off the remote rather than carrying --repo. The remote's
	// capitalization is what the calls inside it carry, which is why they are
	// addressed to KyleKing rather than to the row's kyleking.
	inside := func(in ghcassette.Interaction) ghcassette.Interaction {
		in = addressed(in, "KyleKing/second-look", 101)
		if i := slices.Index(in.Args, "--repo"); i >= 0 {
			in.Args = slices.Delete(in.Args, i, i+2)
		}

		return in
	}

	c.Interactions = append(c.Interactions,
		addressed(recorded.Interactions[0], "kyleking/second-look", 101),
		dashboardInteraction(clone),
		inside(recorded.Interactions[0]),
		inside(recorded.Interactions[1]),
		inside(recorded.Interactions[0]),
		inside(commitsInteraction(nil, nil)),
	)

	for _, in := range threadInteraction(t) {
		c.Interactions = append(c.Interactions, addressed(in, "KyleKing/second-look", 101))
	}

	restamp(c, sha)

	path := filepath.Join(t.TempDir(), "inbox-checkout.golden")
	if err := ghcassette.Save(path, c); err != nil {
		t.Fatalf("writing the derived cassette: %v", err)
	}

	return path
}

// dashboardInteraction is gh repo-dashboard naming the clone the test made as
// the one checkout of the fixture repository, clean enough to lease without a
// stash question.
func dashboardInteraction(clone string) ghcassette.Interaction {
	return ghcassette.Interaction{
		Args: []string{"repo-dashboard", "--cli", "-depth", checkouts.Depth},
		Stdout: fmt.Sprintf(
			`{"repos":[{"path":%q,"branch":%q,"remote":"kyleking/second-look","worktrees":[],"dirty":false}]}`,
			clone, headBranch),
	}
}

// TestInboxScreenApprovesOnTheSecondPress is the one verb on a row that sends
// something GitHub keeps. One press arms it and says so, and the second sends
// the approval the cassette expects.
func TestInboxScreenApprovesOnTheSecondPress(t *testing.T) {
	t.Parallel()

	cassette := withApprove(t)
	s := ghcassette.Replay(t, cassette)
	home := quietHome(t)

	sc := openReview(t, s, t.TempDir(),
		"HOME="+home, "XDG_CONFIG_HOME="+home+"/.config", "XDG_CACHE_HOME="+home+"/.cache", "inbox")
	sc.await("aragonite#100")

	recorded, err := ghcassette.Load(cassette)
	if err != nil {
		t.Fatalf("loading the derived cassette: %v", err)
	}

	// The approval takes the row out of the queue, and the batched read of
	// every row's facts goes out only once the last search lands. Approving
	// before then leaves the row out of that read, which then asks for a set
	// of ids the cassette never recorded, so every call but the approval is
	// waited for first.
	sc.awaitPlayed(s, len(recorded.Interactions)-1)

	sc.press("/aragonite#100")
	sc.press("\r")

	sc.press("Pa")
	sc.await("again to approve")

	// The footer clips to the frame, so what it says is checked short and the
	// cassette is what proves the request went out. The queue already draws an
	// approved row, so the word is looked for only in what the second press
	// drew, and q waits for the approval itself: quitting on the row's word
	// left the request unsent under load.
	sent := sc.mark()
	sc.press("Pa")

	sc.awaitPlayed(s, len(recorded.Interactions))
	sc.awaitFrom(sent, "approved")

	sc.press("q")
	sc.wait()

	s.RequireAllPlayed(t)
	requireEvicted(t, home, "kyleking/aragonite", 100)
}

// requireEvicted fails when the inbox snapshot a run left still holds a row or a
// fact for the pull request, which would paint it as it stood before the reader
// acted on it.
func requireEvicted(t *testing.T, home, repository string, number int) {
	t.Helper()

	got, _, ok := snapshotsIn(home, time.Now).Inbox()
	if !ok {
		t.Fatal("the run left no inbox snapshot")
	}

	rows := 0

	for i := range got.Buckets {
		for j := range got.Buckets[i].Items {
			r := &got.Buckets[i].Items[j]
			rows++

			if r.Repository == repository && r.Number == number {
				t.Errorf("the snapshot still paints %s#%d", repository, number)
			}
		}
	}

	if rows == 0 {
		t.Error("the snapshot holds no rows at all, so it proves nothing about the one evicted")
	}

	if _, held := got.Facts[fmt.Sprintf("%s#%d", repository, number)]; held {
		t.Errorf("the snapshot still holds the facts read for %s#%d", repository, number)
	}
}

// withApprove is the three searches plus the approval the second A sends. The
// answer is empty because gh prints nothing on success and the exit code is
// what says it worked.
func withApprove(t *testing.T) string {
	t.Helper()

	c := onScreen(t)
	c.Interactions = append(c.Interactions, ghcassette.Interaction{
		Args: []string{"pr", "review", "100", "--repo", "kyleking/aragonite", "--approve"},
	})

	path := filepath.Join(t.TempDir(), "inbox-approve.golden")
	if err := ghcassette.Save(path, c); err != nil {
		t.Fatalf("writing the derived cassette: %v", err)
	}

	return path
}

// M merges a pull request that is approved with passing checks, on the second
// press, with the squash the review screen's M makes. On any other row it does
// nothing and says why, which the cassette proves by holding no merge for it.
func TestInboxScreenMergesOnTheSecondPress(t *testing.T) {
	t.Parallel()

	c := onScreen(t)
	c.Interactions = append(c.Interactions, ghcassette.Interaction{
		Args: []string{"pr", "merge", "130", "--squash", "--delete-branch", "--repo", "kyleking/aragonite"},
	})

	path := filepath.Join(t.TempDir(), "inbox-merge.golden")
	if err := ghcassette.Save(path, c); err != nil {
		t.Fatalf("writing the derived cassette: %v", err)
	}

	s := ghcassette.Replay(t, path)
	home := quietHome(t)

	sc := openReview(t, s, t.TempDir(),
		"HOME="+home, "XDG_CONFIG_HOME="+home+"/.config", "XDG_CACHE_HOME="+home+"/.cache", "inbox")
	sc.await("approved")

	// The merge takes the row out of the queue, so it waits for the facts
	// read that goes out after the last search, as the approval's test does.
	merged, err := ghcassette.Load(path)
	if err != nil {
		t.Fatalf("loading the derived cassette: %v", err)
	}

	sc.awaitPlayed(s, len(merged.Interactions)-1)

	sc.press("/aragonite#130")
	sc.press("\r")
	sc.press("M")
	sc.await("M again to squash-merge")

	sc.press("M")
	sc.await("merged kyleking/aragonite#130")
	sc.awaitRecorded(s, path)

	sc.press("q")
	sc.wait()

	s.RequireAllPlayed(t)
	requireEvicted(t, home, "kyleking/aragonite", 130)
}

// TestInboxScreenCommentsThroughTheEditor is the one verb that leaves the screen
// and comes back: m closes it, $EDITOR writes the body, gh posts it on the pull
// request itself, and the queue is drawn again.
func TestInboxScreenCommentsThroughTheEditor(t *testing.T) {
	t.Parallel()

	const body = "Rebased this onto main, CI is green now."

	cassette := withComment(t, body)
	s := ghcassette.Replay(t, cassette)
	home := quietHome(t)

	editor := filepath.Join(t.TempDir(), "editor")
	script := "#!/bin/sh\nprintf '" + body + "\\n' > \"$1\"\n"

	stub.Write(t, editor, script)

	sc := openReview(t, s, t.TempDir(),
		"HOME="+home, "XDG_CONFIG_HOME="+home+"/.config", "EDITOR="+editor, "inbox")
	sc.await("aragonite#100")

	// Everything after this point is a second draw of text the first screen
	// already wrote, so the wait has to start where the first one left off.
	sc.press("/aragonite#100")
	sc.press("\r")

	from := sc.mark()

	sc.press("i")
	back := sc.awaitFrom(from, "commented on kyleking/aragonite#100")

	// The redraw rewrites only changed digits, so the header count never appears
	// whole. A row is written whole, so an excluded row's absence proves the filter.
	// The subject is what survives the narrowest frame: the prefix, the author,
	// and the owner do not.
	sc.awaitFrom(back, "read the head")

	if after := sc.text()[back:]; strings.Contains(after, "hello-world#112") {
		t.Errorf("the queue came back unnarrowed, listing a row the filter excludes:\n%s", after)
	}

	recorded, err := ghcassette.Load(cassette)
	if err != nil {
		t.Fatalf("loading the derived cassette: %v", err)
	}

	sc.awaitPlayed(s, len(recorded.Interactions))

	sc.press("q")
	sc.wait()

	s.RequireAllPlayed(t)
}

// withComment is the searches, the comment m sends, then the searches again for
// the queue it returns to. That queue paints from the snapshot the first one
// saved, whose facts are minutes old and unchanged, so it reads none again.
func withComment(t *testing.T, body string) string {
	t.Helper()

	c := onScreen(t)
	searches := c.Interactions
	again := slices.DeleteFunc(slices.Clone(searches), func(in ghcassette.Interaction) bool {
		return slices.Equal(in.Args[:2], []string{"api", "graphql"})
	})

	c.Interactions = append(append([]ghcassette.Interaction{}, searches...), ghcassette.Interaction{
		Args: []string{"pr", "comment", "100", "--repo", "kyleking/aragonite", "--body", body},
	})
	c.Interactions = append(c.Interactions, again...)

	path := filepath.Join(t.TempDir(), "inbox-comment.golden")
	if err := ghcassette.Save(path, c); err != nil {
		t.Fatalf("writing the derived cassette: %v", err)
	}

	return path
}

// A config that will not parse leaves a working queue, and its complaint goes to
// stderr: --json puts a document on stdout and a warning in front of it is a
// document nothing can parse.
func TestInboxWithABrokenConfig(t *testing.T) {
	t.Parallel()

	home := quietHome(t)

	dir := filepath.Join(home, ".config", "second-look")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "config.toml"),
		[]byte("[[section]]\nname = \"mine\"\nfilters = \"is:open\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s := ghcassette.Replay(t, inboxCassettePath(t))

	res := runCLIEnv(t, s, t.TempDir(), homeEnv(home), "inbox", "--json")
	if res.code != 0 {
		t.Fatalf("inbox --json failed: %s%s", res.stdout, res.stderr)
	}

	if !strings.HasPrefix(strings.TrimSpace(res.stdout), "[") {
		t.Errorf("the warning landed in the JSON:\n%s", res.stdout)
	}

	if !strings.Contains(res.stderr, "filters") {
		t.Errorf("the broken key was never named:\n%s", res.stderr)
	}

	// The built-in buckets are what a broken config falls back to.
	if !strings.Contains(res.stdout, "to review") {
		t.Errorf("the queue is empty rather than built-in:\n%s", res.stdout)
	}

	s.RequireAllPlayed(t)
}

// The mark says a row was started before the counts say how far, since the
// queue already ranks started work first and never said so.
func TestTheQueueSaysWhatAStagedReviewHolds(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name                  string
		ready, draft, replies int
		want                  string
	}{
		{"nothing yet", 0, 0, 0, "● staged  "},
		{"one of each", 1, 1, 1, "● 1 ready 1 draft 1 reply  "},
		{"several", 4, 0, 2, "● 4 ready 2 replies  "},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			if got := main.StagedMark(c.ready, c.draft, c.replies); got != c.want {
				t.Errorf("StagedMark() is %q, want %q", got, c.want)
			}
		})
	}
}

// l on a row picks labels from the repository's, one `gh label list` for the
// repository, and enter sets or clears the one under the cursor through the
// issues endpoint. The row says so before the forge answers, and the cassette
// holds the three calls that prove which ones went out.
func TestInboxScreenLabelsAPullRequest(t *testing.T) {
	t.Parallel()

	at := labels.Target{Repo: "kyleking/aragonite", Number: 100}

	c := onScreen(t)
	c.Interactions = append(c.Interactions,
		ghcassette.Interaction{
			Args: labels.ListArgs(at.Repo),
			Stdout: `[{"color":"5319e7","description":"hand the fixes to the bot","name":"watch-doggo-fix"},` +
				`{"color":"d4c5f9","description":"","name":"needs-review"}]`,
		},
		ghcassette.Interaction{Args: labels.SetArgs(at, "watch-doggo-fix", true), Stdout: "[]"},
		ghcassette.Interaction{Args: labels.SetArgs(at, "needs-review", false), Stdout: "[]"},
	)

	path := filepath.Join(t.TempDir(), "inbox-labels.golden")
	if err := ghcassette.Save(path, c); err != nil {
		t.Fatalf("writing the derived cassette: %v", err)
	}

	s := ghcassette.Replay(t, path)
	home := quietHome(t)

	sc := openReview(t, s, t.TempDir(), "HOME="+home, "XDG_CONFIG_HOME="+home+"/.config", "inbox")
	sc.await("aragonite#100")
	sc.press("/aragonite#100")
	sc.press("\r")

	sc.press("l")
	sc.await("hand the fixes to the bot")
	sc.press("doggo")
	sc.press("\r")
	sc.await("added watch-doggo-fix")

	sc.press("\x7f\x7f\x7f\x7f\x7f")
	sc.press("needs")
	sc.press("\r")
	sc.await("removed needs-review")
	sc.awaitRecorded(s, path)
	sc.press("\x1b")
	sc.press("q")
	sc.wait()

	s.RequireAllPlayed(t)
}

// onScreenPath is onScreen saved where a replay reads it.
func onScreenPath(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "inbox-on-screen.golden")
	if err := ghcassette.Save(path, onScreen(t)); err != nil {
		t.Fatalf("writing the derived cassette: %v", err)
	}

	return path
}

// The terminal sizes the queue is driven at: the smallest it draws rows in and
// a roomy one, either side of the breakpoint that decides which columns show.
var queueSizes = []size{{80, 24}, {120, 40}}

// openQueueAt opens the inbox on a terminal of sz and waits for its rows.
func openQueueAt(t *testing.T, sz size, env ...string) *screen {
	t.Helper()

	home := quietHome(t)
	s := ghcassette.Replay(t, onScreenPath(t))

	args := append([]string{"HOME=" + home, "XDG_CONFIG_HOME=" + home + "/.config"}, env...)
	sc := openAt(t, sz, s, t.TempDir(), append(args, "inbox")...)

	sc.awaitFrame("the queue's rows", func(frame []string) bool {
		return strings.Contains(strings.Join(frame, "\n"), "gh-sweep#102")
	})

	return sc
}

// The terminal is resized under a running queue the way a window is dragged.
// What the reader is left with is the frame for the new size and nothing of the
// old one: a column the narrower frame has no room for is gone rather than
// drawn over, and a terminal below the minimum says so and comes back.
func TestTheQueueRedrawsWhenTheTerminalResizes(t *testing.T) {
	t.Parallel()

	// dependabot is an author, which the grid shows from 112 columns.
	const author = "dependabot"

	for _, tc := range []struct {
		name  string
		from  size
		steps []size
		shows bool
	}{
		{"narrower", size{120, 40}, []size{{80, 24}}, false},
		{"wider", size{80, 24}, []size{{120, 40}}, true},
		{"below the minimum and back", size{120, 40}, []size{{60, 8}, {120, 40}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sc := openQueueAt(t, tc.from)

			for _, step := range tc.steps {
				sc.resize(step)
			}

			last := tc.steps[len(tc.steps)-1]

			// The footer is the last row, which only a frame drawn for the new
			// height has: the old one is still on screen until the redraw lands.
			// The header has to be back on the first row as well, because Bubble
			// Tea draws the new size inside the old scroll margins first and that
			// frame, footer and all, sits scrolled up until fullMargins resets the
			// margins and repaints. Under load the wait could land on it.
			frame := sc.awaitFrame("the repaired frame for the new size", func(frame []string) bool {
				return len(frame) == last.rows && strings.Contains(frame[1], "second-look") &&
					strings.Contains(frame[last.rows-1], "enter review") &&
					strings.Contains(strings.Join(frame, "\n"), "gh-sweep#102")
			})

			if got := strings.Contains(strings.Join(frame, "\n"), author); got != tc.shows {
				t.Errorf("at %dx%d the author column is drawn = %v, want %v:\n%s",
					last.cols, last.rows, got, tc.shows, strings.Join(frame, "\n"))
			}

			if !strings.Contains(frame[1], "second-look") {
				t.Errorf("the header is not the first row of the page:\n%s", strings.Join(frame, "\n"))
			}

			if !strings.Contains(frame[len(frame)-1], "enter review") {
				t.Errorf("the footer is not the last row:\n%s", strings.Join(frame, "\n"))
			}

			sc.press("q")
			sc.wait()
		})
	}
}

// A terminal below the minimum draws no rows at all, only the way out of it.
func TestTheQueueSaysWhenTheTerminalIsTooSmall(t *testing.T) {
	t.Parallel()

	sc := openQueueAt(t, size{120, 40})
	sc.resize(size{60, 8})

	frame := sc.awaitFrame("the too-small notice", func(frame []string) bool {
		return strings.Contains(strings.Join(frame, "\n"), "too small")
	})

	if text := strings.Join(frame, "\n"); strings.Contains(text, "gh-sweep#102") {
		t.Errorf("rows were drawn into a terminal too small for them:\n%s", text)
	}

	sc.press("q")
	sc.wait()
}

// Every way out of the queue gives the terminal back as it was found, at every
// size: the alternate screen is left, the cursor is shown, and no input mode the
// screen turned on is still on, or the shell prompt that follows is unusable.
// Esc is not a way out: the queue is the top, so it says q quits and q does.
func TestTheQueueGivesTheTerminalBackOnEveryQuit(t *testing.T) {
	t.Parallel()

	for _, sz := range queueSizes {
		for _, quit := range []struct{ name, first, keys string }{
			{"q", "", "q"}, {"esc then q", "\x1b", "q"}, {"ctrl-c", "", "\x03"},
		} {
			t.Run(fmt.Sprintf("%s at %dx%d", quit.name, sz.cols, sz.rows), func(t *testing.T) {
				t.Parallel()

				sc := openQueueAt(t, sz)

				if quit.first != "" {
					at := sc.mark()
					sc.press(quit.first)
					sc.awaitFrom(at, "q quits")
				}

				sc.press(quit.keys)

				if code := sc.wait(); code != 0 {
					t.Fatalf("quitting exited %d:\n%s", code, sc.text())
				}

				requireTerminalGivenBack(t, sc.raw())
			})
		}
	}
}

// With NO_COLOR set the queue draws no color at all, and the row under the
// cursor, which a band cannot mark, is the one reversed row.
func TestTheQueueDrawsNoColorUnderNOCOLOR(t *testing.T) {
	t.Parallel()

	for _, sz := range queueSizes {
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			t.Parallel()

			sc := openQueueAt(t, sz, "NO_COLOR=1")

			// The rows draw before the batched read sorts them into lanes, and
			// the cursor moves with its row while it does.
			sc.awaitFrame("the lanes after the read", func(frame []string) bool {
				return strings.Contains(strings.Join(frame, "\n"), "ready to merge  1")
			})

			requireNoColor(t, sc.raw())

			if rows := sc.reversedRows(); len(rows) != 1 {
				t.Errorf("rows %v are reversed, want exactly one:\n%s", rows, strings.Join(sc.frame(), "\n"))
			}

			sc.press("q")
			sc.wait()
		})
	}
}

// requireNoColor fails on any SGR sequence in raw that sets a color.
func requireNoColor(t *testing.T, raw string) {
	t.Helper()

	for _, params := range sgrParams(raw) {
		if slices.ContainsFunc(params, isColorParam) {
			t.Fatalf("the screen set a color under NO_COLOR: %q", params)
		}
	}
}

// sgrAttr matches a select-graphic-rendition sequence and captures its
// parameters.
var sgrAttr = regexp.MustCompile(`\x1b\[([0-9;:]*)m`)

// sgrParams is the parameters of every SGR sequence in raw, split at the
// separators.
func sgrParams(raw string) [][]string {
	found := sgrAttr.FindAllStringSubmatch(raw, -1)
	out := make([][]string, 0, len(found))

	for _, m := range found {
		out = append(out, strings.FieldsFunc(m[1], func(r rune) bool { return r == ';' || r == ':' }))
	}

	return out
}

// isColorParam reports an SGR parameter that sets a foreground, background, or
// underline color, which are the ones NO_COLOR rules out.
func isColorParam(p string) bool {
	n, err := strconv.Atoi(p)
	if err != nil {
		return false
	}

	switch {
	case n >= 30 && n <= 38, n >= 40 && n <= 48, n >= 90 && n <= 97, n >= 100 && n <= 107, n == 58:
		return true
	}

	return false
}

// A row recedes when nothing is asked of the reader: a waiting or merged row,
// and a stack member whose own lane is behind the stack's. The last says why in
// its status, since a grey row in an action lane would otherwise say nothing.
func TestTheQueueRecedesRowsThatAskNothingOfTheReader(t *testing.T) {
	t.Parallel()

	stacked := func(lane inbox.Lane, short string) inbox.Known {
		return inbox.Known{
			Judgement: inbox.Judgement{Lane: lane, Short: short},
			Stack:     inbox.Stack{ID: "o/r#1", Position: 2, Size: 2},
		}
	}

	for _, tc := range []struct {
		name   string
		lane   inbox.Lane
		known  inbox.Known
		dim    bool
		status string
	}{
		{name: "needs action", lane: inbox.LaneBack},
		{name: "waiting", lane: inbox.LaneWaiting, dim: true},
		{name: "merged", lane: inbox.LaneMerged, dim: true},
		{
			name: "stacked behind a later lane", lane: inbox.LaneBack,
			known: stacked(inbox.LaneWaiting, ""), dim: true, status: "waiting on others",
		},
		{
			name: "stacked behind a later lane with its own status", lane: inbox.LaneBack,
			known: stacked(inbox.LaneWaiting, "pushed"), dim: true,
		},
		{name: "stacked in an earlier lane", lane: inbox.LaneBack, known: stacked(inbox.LaneReady, "")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p := inbox.PullRequest{Repository: "o/r", Number: 2, Title: "fix: a thing"}
			known := map[string]inbox.Known{artifact.PRKey("o/r", 2): tc.known}
			rows := main.QueueRows([]inbox.PullRequest{p}, tc.lane, known)
			said := main.WordsOf(rows[0].Cells["status"].Spans)

			if rows[0].Dim != tc.dim {
				t.Errorf("Dim is %v, want %v", rows[0].Dim, tc.dim)
			}

			if tc.status != "" && !strings.Contains(said, tc.status) {
				t.Errorf("the status says %q, want it to name %q", said, tc.status)
			}
		})
	}
}

// The commit prefix is on the row only where the title column can spare it,
// since the inspector spells it out. The frame is drawn across the breakpoint.
func TestTheQueueKeepsTheCommitPrefixOffANarrowTitleColumn(t *testing.T) {
	t.Parallel()

	lanes := []inbox.Bucket{{Name: "back to you", Items: []inbox.PullRequest{
		{Repository: "o/r", Number: 2, Title: "refactor(forge): move the pull request type out of the module"},
	}}}

	for _, tc := range []struct {
		width  int
		prefix bool
	}{{80, false}, {108, true}, {160, true}} {
		t.Run(strconv.Itoa(tc.width), func(t *testing.T) {
			t.Parallel()

			rows := strings.SplitN(main.QueueFrame(lanes, tc.width, 24), "\n", 8)
			got := strings.Contains(strings.Join(rows[:6], "\n"), "refactor(forge)")

			if got != tc.prefix {
				t.Errorf("the prefix is drawn on the row = %v, want %v:\n%s", got, tc.prefix, strings.Join(rows, "\n"))
			}
		})
	}
}
