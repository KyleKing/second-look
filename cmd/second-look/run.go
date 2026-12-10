package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/kyleking/aragonite/cache"
	"github.com/kyleking/aragonite/diff"
	"github.com/kyleking/aragonite/keyusage"
	"github.com/kyleking/aragonite/tui/coach"
	"github.com/kyleking/aragonite/vcs"

	"github.com/kyleking/second-look/internal/acp"
	"github.com/kyleking/second-look/internal/advisory"
	"github.com/kyleking/second-look/internal/agents"
	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/blob"
	"github.com/kyleking/second-look/internal/brief"
	"github.com/kyleking/second-look/internal/config"
	"github.com/kyleking/second-look/internal/conversations"
	"github.com/kyleking/second-look/internal/get"
	"github.com/kyleking/second-look/internal/ghrun"
	"github.com/kyleking/second-look/internal/humanize"
	"github.com/kyleking/second-look/internal/inbox"
	"github.com/kyleking/second-look/internal/jjseen"
	"github.com/kyleking/second-look/internal/journal"
	"github.com/kyleking/second-look/internal/lease"
	"github.com/kyleking/second-look/internal/local"
	"github.com/kyleking/second-look/internal/plan"
	"github.com/kyleking/second-look/internal/post"
	"github.com/kyleking/second-look/internal/prepared"
	"github.com/kyleking/second-look/internal/prstate"
	"github.com/kyleking/second-look/internal/react"
	"github.com/kyleking/second-look/internal/skill"
	"github.com/kyleking/second-look/internal/snapshot"
	"github.com/kyleking/second-look/internal/threads"
	"github.com/kyleking/second-look/internal/tui"
	"github.com/kyleking/second-look/internal/versions"
)

var (
	// An agent that runs the one command the skill tells it not to lands here.
	// Bubble Tea's own refusal names a missing device, which says nothing about
	// what to run instead.
	errNoTerminal = errors.New("the review screen needs a terminal and there is none here; " +
		"read the prepared review with second-look show <pr>, or open the screen from a terminal")
	errNotAPRNumber   = errors.New("not a pull request number")
	errUnknownCommand = errors.New("unknown command; try second-look -h")
	errUsageComment   = errors.New("usage: second-look comment add <pr>")
	errUsageGet       = errors.New("usage: second-look get <pr>")
	errUsagePost      = errors.New("usage: second-look post <pr> [--dry-run | [--only <id>] [--fixes " +
		tui.HandNames() + "]]")
	errUsageReview   = errors.New("usage: second-look <pr>")
	errUsageInbox    = errors.New("usage: second-look inbox [--json]")
	errUsageThreads  = errors.New("usage: second-look threads [--json]")
	errUsageReviews  = errors.New("usage: second-look reviews [--json]")
	errUsageContext  = errors.New("usage: second-look context <pr> <comment-id>")
	errUsageTodo     = errors.New("usage: second-look todo <pr>")
	errUsageShow     = errors.New("usage: second-look show <pr> [--diff|--payload|--threads]")
	errUsageSkill    = errors.New("usage: second-look skill")
	errUsageLocal    = errors.New("usage: second-look local [--branch] [--base <ref>] | --range A..B | -r <revset>")
	errUsageGC       = errors.New("usage: second-look gc [--dry-run] [--stale]")
	errUsageStatus   = errors.New("usage: second-look status")
	errUsageJournal  = errors.New("usage: second-look journal")
	errUsageKeys     = errors.New("usage: second-look keys")
	errCheckoutMoved = errors.New("the checkout has moved past the reviewed head")
)

// The two flags every listing command takes, named so the switch and the
// terminal check cannot disagree about their spelling.
const (
	helpArg = "help"
	jsonArg = "--json"
)

// The keys named in more than one screen's legend, so the three cannot drift.
const (
	enterKey   = "enter"
	refreshKey = "ctrl+l"
	// What enter and the space tick do to a queue row.
	readWord = "read"
)

// The keys all three list screens share. They are one tui.List, so a reader
// should not have to learn three vocabularies for the same keys.
func helpMove() [][2]string {
	return [][2]string{
		{"j/k, ctrl+u/d, gg/G", "move, half page, top and bottom"},
		{"ctrl+e/ctrl+y", "scroll without moving the cursor"},
		{"]u/[u", "the next and previous row that still needs a look"},
		{"n/N", "the last ]/[ motion again, or back"},
		{"1/2/3, ]q/[q", "the queue to read: the inbox, the conversations, what is staged here"},
		{"Y", "yank the row's reference, owner/repo#number"},
	}
}

func helpGroup() [][2]string {
	return [][2]string{
		{"tab", "the next group"},
		{"/", "narrow to the rows carrying a word; esc puts them back"},
		{"f, F", "read one repository across all three queues, and every one again"},
		{"/kind:thread", "in the prompt: keep one sort of row; thread, comment, review"},
	}
}

func helpLeave() [][2]string {
	return [][2]string{{"esc", "clear a repository focus, then a filter"}, {"q", "quit"}}
}

// prose is the sentence or two a legend needs past its keys, as rows carrying
// no key of their own.
func prose(lines ...string) [][2]string {
	out := make([][2]string, 0, len(lines)+1)
	out = append(out, [2]string{})

	for _, l := range lines {
		out = append(out, [2]string{"", l})
	}

	return out
}

// helpFor assembles a legend from the shared keys, a screen's own, and its
// closing prose.
func helpFor(parts ...[][2]string) [][2]string {
	var out [][2]string
	for _, p := range parts {
		out = append(out, p...)
	}

	return out
}

// appName is this program's share of the user's cache directory.
const appName = "second-look"

// installCache puts the version cards' disk store under the user's cache
// directory. A store that cannot be resolved leaves the cards to memory, which
// is not worth failing a run over.
func installCache() {
	if d, err := cache.UserDiskCache(appName); err == nil {
		cache.SetDiskCache(d)
	}
}

// openSnapshots is the store the queue paints from. Without a cache directory
// it keeps snapshots for this run alone, so a return from a review still paints.
func openSnapshots() *snapshot.Store {
	d, err := cache.UserDiskCache(appName)
	if err != nil {
		return snapshot.Open(nil, time.Now)
	}

	return snapshot.Open(d, time.Now)
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	installCache()

	rec := keyusage.Open(usageApp)
	defer rec.Close() //nolint:errcheck // a usage log that failed to close lost nothing the command needs

	rec.Invoke(cliRoot, args)

	if len(args) == 0 {
		return reviewCurrent(ctx, stdin, stdout)
	}

	commands := map[string]func() error{
		cmdAgent:   func() error { return agentCmd(ctx, args[1:], stdout) },
		"get":      func() error { return getCmd(ctx, args[1:], stdin, stdout) },
		"local":    func() error { return localCmd(ctx, args[1:], stdout) },
		cmdComment: func() error { return commentCmd(ctx, args[1:], stdin, stdout) },
		"plan":     func() error { return planCmd(ctx, args[1:], stdin, stdout) },
		"show":     func() error { return showCmd(ctx, args[1:], stdout) },
		"context":  func() error { return contextCmd(ctx, args[1:], stdout) },
		"todo":     func() error { return todoCmd(ctx, args[1:], stdout) },
		"post":     func() error { return postCmd(ctx, args[1:], stdout) },
		"inbox":    func() error { return inboxCmd(ctx, args[1:], stdin, stdout) },
		"image":    func() error { return imageCmd(ctx, args[1:], stdin, stdout) },
		cmdThreads: func() error { return threadsCmd(ctx, args[1:], stdin, stdout) },
		"reviews":  func() error { return reviewsCmd(ctx, args[1:], stdin, stdout) },
		"session":  func() error { return sessionCmd(ctx, args[1:], stdout) },
		"status":   func() error { return statusCmd(ctx, args[1:], stdout) },
		"journal":  func() error { return journalCmd(args[1:], stdout) },
		"keys":     func() error { return keysCmd(args[1:], stdout) },
		"gc":       func() error { return gcCmd(ctx, args[1:], stdout) },
		"later":    func() error { return laterCmd(args[1:], stdout) },
		"retro":    func() error { return retroCmd(ctx, args[1:], stdout) },
		"skill":    func() error { return skillCmd(args[1:], stdout) },
	}

	switch args[0] {
	case "-h", helpFlag, helpArg:
		return write(stdout, helpText(args[0]))
	default:
		if cmd, ok := commands[args[0]]; ok {
			return cmd()
		}

		return reviewCmd(ctx, args, stdin, stdout)
	}
}

// reviewCurrent opens the review for whatever the checkout is standing on.
// Which review a branch means is never guessed: standing somewhere that names
// none opens the queue on what is staged, and every other failure is the read
// going wrong and is reported. A pipe gets the error, having no screen.
func reviewCurrent(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	number, err := get.Current(ctx, ".")
	if err != nil {
		if namesNothing(err) && onATerminal() {
			return openQueue(ctx, tabReviews, stdin, stdout)
		}

		return fmt.Errorf("opening this branch's review: %w", err)
	}

	return openRef(ctx, ref{number: number}, stdin, stdout)
}

func namesNothing(err error) bool {
	return errors.Is(err, get.ErrNoPRForBranch) || errors.Is(err, get.ErrNotARepo)
}

func reviewCmd(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	r, err := parseRef(args[0])
	if err != nil {
		return fmt.Errorf("%w: %q", errUnknownCommand, args[0])
	}

	if len(args) > 1 {
		return errUsageReview
	}

	return openRef(ctx, r, stdin, stdout)
}

// onATerminal reports whether a screen can be drawn. Both ends are checked
// because a run with either one redirected is a run whose output someone is
// reading as text.
func onATerminal() bool {
	return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
}

// currentRepo is the owner/name this checkout files reviews against, or empty
// when there is no reading it. It is empty rather than an error because the
// conversation queue works anywhere with a gh login, and only staging a reply
// needs to know which repository this is.
func currentRepo(ctx context.Context) string {
	name, err := get.Repository(ctx, ".")
	if err != nil {
		return ""
	}

	return name
}

// currentHead is where this checkout stands, or empty where there is no reading
// it. A row's code is only reachable from here when the two agree.
func currentHead(ctx context.Context) string {
	head, err := vcs.HeadSHA(ctx, ".")
	if err != nil {
		return ""
	}

	return head
}

// openRef opens the review for a pull request named on the command line or
// chosen off a list.
func openRef(ctx context.Context, r ref, stdin io.Reader, stdout io.Writer) error {
	t, err := get.Resolve(ctx, ".", r.owner, r.repo, r.number)
	if err != nil {
		return fmt.Errorf("opening %s: %w", r, err)
	}

	// A review run on its own owes the same exit a queue does: any checkout it
	// leased on the way is handed back.
	return errors.Join(openReview(ctx, adoptLease(ctx, t), stdin, stdout, r.land),
		releaseClaims(stdout))
}

// adoptLease points a detached target's working copy at the checkout this
// session leased, so the shell key and a dispatched agent read the tree the
// sitting claimed. A lease whose directory no longer holds the repository is
// left alone rather than adopted.
func adoptLease(ctx context.Context, t get.Target) get.Target {
	if !t.Detached() {
		return t
	}

	ours := lease.Ours(get.Host, t.RepoID())
	if ours == nil {
		return t
	}

	here, err := get.Here(ctx, ours.Record.Path, t.Number)
	if err != nil || !strings.EqualFold(here.RepoID(), t.RepoID()) {
		return t
	}

	return here
}

// openReview draws the review screen, and answers C by moving the working copy
// onto the pull request and drawing it again.
//
// The move happens out here because the screen has to give the terminal back
// first: the stash question needs stdin, and two programs cannot own the
// terminal at once.
func openReview(ctx context.Context, t get.Target, stdin io.Reader, stdout io.Writer, land int64) error {
	out, err := review(ctx, t, stdin, stdout, land, nil)
	if err != nil {
		return err
	}

	return afterReview(ctx, t, out, stdin, stdout, land, nil)
}

// afterReview performs what a review screen was left for and carries the
// sitting on from there, which is the same work whether the screen was opened
// from the command line or from the queue.
func afterReview(
	ctx context.Context, t get.Target, out tui.Outcome, stdin io.Reader, stdout io.Writer, land int64, did *touched,
) error {
	for {
		if out.Next {
			next, ok, err := afterPosting(ctx, t, stdout)
			if err != nil || !ok {
				return err
			}

			// The next review is another pull request, and the landing belongs
			// to the one just posted.
			t, land = next, 0
		}

		if out.Queue {
			return openQueue(ctx, tabInbox, stdin, stdout, out.Parked)
		}

		if !out.Checkout && !out.Next {
			return nil
		}

		var err error
		if t, err = moveTree(ctx, t, out, stdin, stdout); err != nil {
			return err
		}

		if out, err = review(ctx, t, stdin, stdout, land, did); err != nil {
			return err
		}
	}
}

// moveTree puts the working copy where the next read needs it. A detached
// target claims a clone when C asked for one, which is what gives the shell
// key and a dispatched agent a tree; an attached one moves onto the pull
// request head, asking before it stashes.
func moveTree(
	ctx context.Context, t get.Target, out tui.Outcome, stdin io.Reader, stdout io.Writer,
) (get.Target, error) {
	if t.Detached() {
		if !out.Checkout {
			return t, nil
		}

		r := ref{owner: t.Owner, repo: t.Repo, number: t.Number}
		if err := checkoutRef(ctx, r, stdin, stdout); err != nil {
			return t, err
		}

		return adoptLease(ctx, t), nil
	}

	if err := get.Prepare(ctx, stdout, t, confirm(stdin, stdout)); err != nil {
		return t, fmt.Errorf("checking out #%d: %w", t.Number, err)
	}

	return t, nil
}

// afterPosting is the next review to read once one has posted: the same
// repository's if it has another staged, and the most recent of the rest
// otherwise. The order is the staged list's own, so what a sitting works
// through is what `second-look reviews` says is left.
func afterPosting(ctx context.Context, was get.Target, stdout io.Writer) (get.Target, bool, error) {
	rows, err := staged()
	if err != nil {
		return get.Target{}, false, fmt.Errorf("finding the next review: %w", err)
	}

	repo := was.Owner + "/" + was.Repo

	at, ok := nextStaged(rows, repo, was.Number)
	if !ok {
		return get.Target{}, false, write(stdout, "nothing else is staged\n")
	}

	next, err := get.Resolve(ctx, ".", at.owner, at.repo, at.number)
	if err != nil {
		return get.Target{}, false, fmt.Errorf("opening %s: %w", at, err)
	}

	next = adoptLease(ctx, next)

	if err := write(stdout, "next: "+at.String()+"\n"); err != nil {
		return get.Target{}, false, err
	}

	return next, true, nil
}

// nextStaged picks the row to read next, preferring the repository already in
// hand: a sitting is one repository at a time, and the clone is already on it.
func nextStaged(rows []prepared.Review, repo string, was int) (ref, bool) {
	var other *prepared.Review

	for i := range rows {
		r := &rows[i]
		if r.Broken != "" || (strings.EqualFold(r.Repository, repo) && r.Number == was) {
			continue
		}

		if strings.EqualFold(r.Repository, repo) {
			return refOf(r), true
		}

		if other == nil {
			other = r
		}
	}

	if other == nil {
		return ref{}, false
	}

	return refOf(other), true
}

func refOf(r *prepared.Review) ref {
	owner, name, _ := strings.Cut(r.Repository, "/")

	return ref{owner: owner, repo: name, number: r.Number}
}

// review draws the screen once and reports what it was left through. A pull
// request named on the command line has no queue behind it, so leaving the
// screen ends the program.
func review(
	ctx context.Context, t get.Target, stdin io.Reader, stdout io.Writer, land int64, did *touched,
) (tui.Outcome, error) {
	if !term.IsTerminal(os.Stdin.Fd()) && !term.IsTerminal(os.Stdout.Fd()) {
		return tui.Outcome{}, errNoTerminal
	}

	// The alternate screen owns the terminal until the screen exits, so what the
	// post wrote is held back and reaches the scrollback afterwards. Writing it
	// as it happens draws over the frame.
	var log strings.Builder

	m, err := reviewScreen(ctx, t, &log, land, did, confirm(stdin, stdout), stdout)
	if err != nil {
		return tui.Outcome{}, err
	}

	rec, seen := openUsage()
	defer rec.Close() //nolint:errcheck // a usage log that failed to close lost nothing the review needs

	out, runErr := tui.RunShell(tui.NewReviewShell(ctx, m).WithUsage(rec, seen))

	// The log is written either way: a post that failed partway through still
	// names the endpoints it reached, which is what says whether anything
	// landed on GitHub.
	if err := write(stdout, log.String()); err != nil {
		return tui.Outcome{}, err
	}

	if runErr != nil {
		return tui.Outcome{}, fmt.Errorf("reviewing #%d: %w", t.Number, runErr)
	}

	return out, nil
}

// reviewScreen builds the review screen for a target. The log collects what a
// post writes, which the caller hands to the scrollback once the terminal is
// back. A review staged against a head the pull request moved past asks before
// it is restaged, so a stale open is one answer rather than a trip back to the
// command line; ask stands in for the question where the terminal is already
// taken, which is the queue restaging the same way R would inside the screen.
func reviewScreen(
	ctx context.Context, t get.Target, log *strings.Builder, land int64, did *touched,
	ask get.Confirm, out io.Writer,
) (*tui.Model, error) {
	opened, err := get.Reopen(ctx, out, t, ask)
	if err != nil {
		return nil, fmt.Errorf("opening #%d: %w", t.Number, err)
	}

	opts := []tui.Option{
		tui.WithThreads(opened.Threads), tui.WithAbout(opened.About),
		tui.WithSeen(opened.Read, opened.SeenPath),
		tui.WithSender(sender(t, opened.Path, log, did)), tui.WithTree(tree(opened)),
		tui.WithRepoDir(opened.Work),
		tui.WithReactor(reactor(t, did)),
		tui.WithMerger(merger(t, did)), tui.WithStore(t.Store), tui.WithOpener(opener(t)),
		// A config that will not parse leaves the built-in patterns rather than
		// stopping a review, the same as it leaves the built-in buckets.
		tui.WithGenerated(generatedPatterns()), tui.WithPlanRules(planRules(opened.Review)),
		tui.WithCommits(opened.Commits, opened.NoCommits),
		tui.WithLabeling(labeling(t.Dir())), tui.WithRoster(roster(t.Dir(), opened.Review)),
		tui.WithSharedReader(sharedReader(opened.Work)),
	}
	opts = append(opts, discoverOptions()...)

	if d := dispatcher(t.Dir()); d != nil {
		opts = append(opts, tui.WithDispatcher(d))
	}

	if a := asker(t.Dir()); a != nil {
		opts = append(opts, tui.WithAsker(a))
	}

	if s := agentStarter(t.Dir()); s != nil {
		opts = append(opts, tui.WithAgent(s))
	}

	if d := draftPrompt(); d != "" {
		opts = append(opts, tui.WithDraftPrompt(d))
	}

	if p := agentProbe(); p != nil {
		opts = append(opts, tui.WithAgentProbe(p))
	}

	// Deleting a branch is local housekeeping, so it is only offered where
	// there is a checkout to move: a detached review has no branch to leave.
	if t.Work != "" {
		opts = append(opts, tui.WithCleanup(cleaner(t)))
	}

	reader := blob.Reader{Work: opened.Work, Repo: t.RepoID(), SHA: opened.Review.HeadSHA}
	opts = append(opts,
		tui.WithBlobs(reader.Read), tui.WithHeadSearch(reader.Grep), tui.WithHeadList(reader.List),
		tui.WithRestage(restager(t)),
		tui.WithRounds(rounds(t)), tui.WithCommitReader(commitReader(t)))

	if opened.Work != "" {
		opts = append(opts, tui.WithSlop(slopReader(t, opened.Work, opened.Review.HeadSHA)))
	}

	// A checker runs in a checkout or not at all: a language server resolves
	// what a file imports from the tree around it, and a review staged with
	// none has no tree.
	if p := probeFor(ctx, opened.Work, opened.Diff, reader); p != nil {
		opts = append(opts, tui.WithProber(p))
	}

	// A lockfile can be asked what is known against what it moved to. OSV is a
	// service the lockfile never named, so nothing reaches it until a reader
	// confirms the question — while the registries a lockfile does name are
	// asked behind the first frame, a module's index being where its name
	// already goes.
	opts = append(opts, tui.WithAdvisor(advisory.Client{}), tui.WithVersions(versions.Client{}))

	if land != 0 {
		opts = append(opts, tui.WithAnchor(land))
	}

	// A review read out of the cache reached the screen without asking GitHub
	// anything, so the screen asks behind the first frame instead.
	if opened.Unverified {
		opts = append(opts, tui.WithHeadCheck(func(ctx context.Context) (string, error) {
			return get.CurrentHead(ctx, t)
		}))
	}

	return tui.New(ctx, opened.Review, opened.Diff, opened.Path,
		submitter(t, opened.Path, log, did), opts...), nil
}

// tree is where the working copy stands, which is what the shell key can use
// and the checkout key can offer.
func tree(opened *get.Review) tui.Tree {
	switch {
	case opened.Work == "":
		return tui.TreeNone
	case opened.OnHead:
		return tui.TreeOnHead
	default:
		return tui.TreeElsewhere
	}
}

// submitter posts from inside the review screen. What it returns is the one
// line the footer shows, so it stays short enough to survive a narrow frame,
// and the endpoints it touched go to the log instead.
func submitter(t get.Target, path string, log io.Writer, did *touched) tui.Submitter {
	return func(ctx context.Context, r *artifact.Review) (string, error) {
		if err := post.Guard(ctx, t.Dir(), t.Remote(), r, log); err != nil {
			return "", fmt.Errorf("submitting: %w", err)
		}

		if err := post.Run(ctx, post.GH(), path, r, log); err != nil {
			return "", fmt.Errorf("submitting: %w", err)
		}

		did.addRef(t.Owner, t.Repo, t.Number)

		return post.Summary(r), nil
	}
}

// sender posts one comment from inside the review screen. The guard runs first
// for the same reason it does for a whole review: a comment whose line moved
// would land on whatever now sits there.
func sender(t get.Target, path string, log io.Writer, did *touched) tui.Sender {
	return func(ctx context.Context, r *artifact.Review, id string) (string, error) {
		if err := post.Guard(ctx, t.Dir(), t.Remote(), r, log); err != nil {
			return "", fmt.Errorf("posting %s: %w", id, err)
		}

		if err := post.One(ctx, post.GH(), path, r, id, log); err != nil {
			return "", fmt.Errorf("posting %s: %w", id, err)
		}

		did.addRef(t.Owner, t.Repo, t.Number)

		return "posted " + id + "; it is off the review now", nil
	}
}

// localCmd reviews the checkout's own change rather than a pull request's:
// the working copy's uncommitted work, or with --branch every commit since it
// left the base --base names. Nothing it stages reaches GitHub; the comments
// are notes kept in .second-look/local.toml.
func localCmd(ctx context.Context, args []string, stdout io.Writer) error {
	mode, base, err := parseLocalFlags(args)
	if err != nil {
		return err
	}

	// Without a screen the answer is the diff itself, which is the same thing
	// a pipe wants whether a person or an agent is reading it.
	if !onATerminal() {
		patch, err := local.Patch(ctx, ".", mode, base)
		if err != nil {
			return fmt.Errorf("reading the local diff: %w", err)
		}

		return write(stdout, string(patch))
	}

	m, err := localScreen(ctx, ".", mode, base)
	if err != nil {
		return err
	}

	rec, seen := openUsage()
	defer rec.Close() //nolint:errcheck // a usage log that failed to close lost nothing the review needs

	if _, err := tui.RunShell(tui.NewReviewShell(ctx, m).AtRoot().WithUsage(rec, seen)); err != nil {
		return fmt.Errorf("reviewing the local change: %w", err)
	}

	return nil
}

// --base names the other side of a branch review and so implies --branch: the
// working copy's diff has no base to name. --range and -r stand alone.
func parseLocalFlags(args []string) (local.Mode, string, error) {
	mode, base := local.Worktree, ""

	for i := 0; i < len(args); i++ {
		next := local.Branch

		switch args[i] {
		case "--branch":
			if mode != local.Worktree && mode != local.Branch {
				return 0, "", errUsageLocal
			}

			mode = local.Branch

			continue
		case "--base":
		case "--range":
			next = local.Range
		case "-r":
			next = local.Revset
		default:
			return 0, "", errUsageLocal
		}

		i++
		if i >= len(args) || args[i] == "" || base != "" || (mode != local.Worktree && mode != next) {
			return 0, "", errUsageLocal
		}

		base, mode = args[i], next
	}

	return mode, base, nil
}

// localScreen builds the review screen over the checkout's own diff. The
// forge seams — post, merge, browse, the threads a pull request carries — are
// simply not wired, and the keys that would use them say so.
func localScreen(ctx context.Context, root string, mode local.Mode, base string) (*tui.Model, error) {
	opened, err := local.Open(ctx, root, mode, base)
	if err != nil {
		return nil, fmt.Errorf("opening the local review: %w", err)
	}

	jj := vcs.DetectVCSType(opened.Work) == vcs.TypeJJ
	reader := local.Reader(opened.Work, mode, opened.HeadSHA, jj)

	opts := []tui.Option{
		tui.WithSeen(opened.Read, opened.SeenPath), tui.WithAbout(opened.About),
		tui.WithTree(tui.TreeOnHead), tui.WithStore(opened.Work),
		tui.WithWorkRoot(opened.Work), tui.WithRepoDir(opened.Work),
		tui.WithBlobs(reader.Read), tui.WithHeadSearch(reader.Grep), tui.WithHeadList(reader.List),
		tui.WithRestage(localRestager(root, mode, base)),
		tui.WithGenerated(generatedPatterns()), tui.WithPlanRules(planRules(opened.Review)),
		tui.WithCommits(opened.Commits, opened.NoCommits),
		tui.WithAdvisor(advisory.Client{}), tui.WithVersions(versions.Client{}),
		tui.WithLedger(ledger()), tui.WithCoachLayout(coachLayout()), tui.WithVim(vimFields()),
	}

	if opened.Shared != nil {
		opts = append(opts, tui.WithShared(opened.Shared))
	}

	if d := dispatcher(opened.Work); d != nil {
		opts = append(opts, tui.WithDispatcher(d))
	}

	if a := asker(opened.Work); a != nil {
		opts = append(opts, tui.WithAsker(a))
	}

	if s := agentStarter(opened.Work); s != nil {
		opts = append(opts, tui.WithAgent(s))
	}

	if p := agentProbe(); p != nil {
		opts = append(opts, tui.WithAgentProbe(p))
	}

	if p := probeFor(ctx, opened.Work, opened.Diff, reader); p != nil {
		opts = append(opts, tui.WithProber(p))
	}

	return tui.New(ctx, opened.Review, opened.Diff, opened.Path, localSubmitter(), opts...), nil
}

// localRestager re-reads the checkout's diff: a working copy is edited under
// an open review the way a pull request's head is pushed under one.
func localRestager(root string, mode local.Mode, base string) tui.Restager {
	return func(ctx context.Context) (*tui.Restaged, error) {
		opened, err := local.Open(ctx, root, mode, base)
		if err != nil {
			return nil, fmt.Errorf("re-reading the local diff: %w", err)
		}

		jj := vcs.DetectVCSType(opened.Work) == vcs.TypeJJ
		reader := local.Reader(opened.Work, mode, opened.HeadSHA, jj)

		fresh := &tui.Restaged{
			Review: opened.Review, Diff: opened.Diff, Read: opened.Read,
			Commits: opened.Commits, NoCommits: opened.NoCommits,
			HeadSHA: opened.HeadSHA,
			Blobs:   reader.Read, Search: reader.Grep, Prober: probeFor(ctx, opened.Work, opened.Diff, reader),
		}

		// A nil record stays a nil interface, which is what the screen reads as none.
		if opened.Shared != nil {
			fresh.Shared = opened.Shared
		}

		return fresh, nil
	}
}

// localSubmitter is S on a local review. There is nowhere to post: the
// comments are notes on the work, kept in the artifact.
func localSubmitter() tui.Submitter {
	return func(context.Context, *artifact.Review) (string, error) {
		return "", errLocalPost
	}
}

var errLocalPost = errors.New(
	"a local review's comments are notes in .second-look/local.toml; there is nothing to post to",
)

// merger squash-merges from inside the review screen, which is the one place
// the decision has the diff behind it: the key is only reachable after the
// review is read, and it refuses while anything is still staged.
func merger(t get.Target, did *touched) tui.Merger {
	return func(ctx context.Context, r *artifact.Review) (string, error) {
		if err := mergePullRequest(ctx, t.Dir(), t.Remote(), r.Number); err != nil {
			return "", err
		}

		did.addRef(r.Owner, r.Repo, r.Number)

		// A merged pull request cannot be reviewed again, so what is staged for
		// it is dead weight rather than unfinished work.
		if err := prepared.DiscardAt(t.Store, r.Number); err != nil {
			return "", fmt.Errorf("merged #%d, and clearing what was staged for it: %w", r.Number, err)
		}

		return fmt.Sprintf("merged %s/%s #%d", r.Owner, r.Repo, r.Number), nil
	}
}

// mergePullRequest squash-merges and deletes the branch, the one way a merge
// is made from the review screen and from the queue. An empty remote leaves the
// repository to gh.
func mergePullRequest(ctx context.Context, dir, remote string, number int) error {
	args := []string{"pr", "merge", strconv.Itoa(number), "--squash", "--delete-branch"}
	if remote != "" {
		args = append(args, "--repo", remote)
	}

	if err := ghrun.GH().Run(ctx, dir, args...); err != nil {
		return fmt.Errorf("merging #%d: %w", number, err)
	}

	return nil
}

func short(sha string) string {
	const n = 7
	if len(sha) <= n {
		return sha
	}

	return sha[:n]
}

// cleaner checks out the pull request's base branch and deletes the head
// branch locally, once a reviewer is done with the checkout second-look
// itself moved them onto. It never touches the remote branch: GitHub keeps
// its own copy, so nothing here is a review decision the way merging is.
//
// The delete is forced rather than deferred to git's own "not fully merged"
// check, which would refuse every branch here since a pull request the
// reviewer does not own is rarely merged yet. Force is safe because the
// local branch's tip is checked against r.HeadSHA first: this only ever
// discards a checkout that reads exactly what the review was staged
// against, never a commit the reviewer added on top of it.
func cleaner(t get.Target) tui.Cleanup {
	return func(ctx context.Context, r *artifact.Review) (string, error) {
		head, err := vcs.HeadSHA(ctx, t.Work)
		if err != nil {
			return "", fmt.Errorf("reading the checkout: %w", err)
		}
		if head != r.HeadSHA {
			return "", fmt.Errorf("%w: at %s, not %s; leaving %s alone",
				errCheckoutMoved, short(head), short(r.HeadSHA), r.HeadRef)
		}

		ops := vcs.GetOperations(t.Work)

		if _, _, err := ops.SwitchBranch(ctx, t.Work, r.BaseRef); err != nil {
			return "", fmt.Errorf("checking out %s: %w", r.BaseRef, err)
		}

		if _, _, err := ops.DeleteBranch(ctx, t.Work, r.HeadRef, true); err != nil {
			return "", fmt.Errorf("deleting %s: %w", r.HeadRef, err)
		}

		return fmt.Sprintf("deleted %s locally; checked out %s", r.HeadRef, r.BaseRef), nil
	}
}

// opener shows the pull request in a browser, which is what to do with a review
// the moment it posts: the thread it opened is on GitHub now and nothing local
// carries it any more.
func opener(t get.Target) tui.Opener {
	return func(ctx context.Context, r *artifact.Review) error {
		args := []string{"browse", strconv.Itoa(r.Number)}
		if t.Remote() != "" {
			args = append(args, "--repo", t.Remote())
		}

		if err := ghrun.GH().Run(ctx, t.Dir(), args...); err != nil {
			return fmt.Errorf("opening #%d: %w", r.Number, err)
		}

		return nil
	}
}

// batch is what an agent writes on stdin. It is the schema's fields, local ones
// included, so drafting evidence and drafting the comment are one call.
type batch struct {
	Note     string             `json:"note,omitempty"`
	Body     string             `json:"body,omitempty"`
	Event    string             `json:"event,omitempty"`
	Comments []artifact.Comment `json:"comments"`
}

func getCmd(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) != 1 {
		return errUsageGet
	}

	t, err := target(ctx, args[0])
	if err != nil {
		return err
	}

	if err := get.Prepare(ctx, stdout, t, confirm(stdin, stdout)); err != nil {
		return fmt.Errorf("get %s: %w", args[0], err)
	}

	return nil
}

// stage adds a batch to the review and reports how many of them it held back.
// A comment written by something other than the author is a proposal about
// someone else's code, so it is a draft whatever it arrived as, and the author
// rules on each one. A skip is left alone: that is a finding already declined.
func stage(into *artifact.Review, batch []artifact.Comment) int {
	held := 0

	for i := range batch {
		c := batch[i]
		if c.Status == artifact.StatusReady || c.Status == artifact.StatusLater {
			c.Status = artifact.StatusDraft
			held++
		}

		old := into.Find(c.ID)

		c.StagedBody = c.Body
		if old != nil {
			c.StagedBody = old.StagedBody
			if c.StagedBody == "" && old.Origin != artifact.OriginMe {
				c.StagedBody = old.Body
			}
		}

		// Turns append rather than replace, so answering a comment does not
		// need the whole exchange resent and cannot lose the half already there.
		if old != nil {
			c.Turns = append(slices.Clone(old.Turns), c.Turns...)
		}

		was := ""
		if old != nil {
			was = old.Origin
		}

		c.Origin = origin(into, was)

		into.Upsert(c)
	}

	return held
}

// origin is who a staged entry is attributed to: an entry its author saved stays
// theirs, and anything else is the agent that staged it, whatever the batch claimed.
func origin(into *artifact.Review, was string) string {
	if was == artifact.OriginMe {
		return artifact.OriginMe
	}

	if into.Agent.Tool != "" {
		return into.Agent.Tool
	}

	return "agent"
}

func commentCmd(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) != 2 || args[0] != "add" {
		return errUsageComment
	}

	t, err := target(ctx, args[1])
	if err != nil {
		return err
	}

	path := artifact.Path(t.Store, t.Number)

	r, err := artifact.Load(path)
	if err != nil {
		return fmt.Errorf("loading the prepared review: %w", err)
	}

	var b batch

	dec := json.NewDecoder(stdin)
	dec.DisallowUnknownFields()

	if err := dec.Decode(&b); err != nil {
		return fmt.Errorf("reading the batch: %w", err)
	}

	(&artifact.Review{Comments: b.Comments}).DropLegacySeverity()

	if b.Note != "" {
		r.Note = b.Note
	}
	if b.Body != "" {
		r.Body = b.Body
	}
	if b.Event != "" {
		r.Event = b.Event
	}

	// Validate the whole review before writing any of it, so a bad batch changes
	// nothing rather than landing the comments ahead of the one that failed.
	staged := *r
	staged.Comments = append([]artifact.Comment(nil), r.Comments...)

	held := stage(&staged, b.Comments)

	if err := staged.Validate(); err != nil {
		return fmt.Errorf("the batch was rejected and nothing was written:\n%w", err)
	}

	cached, err := artifact.LoadDiff(t.Store, staged.HeadSHA)
	if err != nil {
		return fmt.Errorf("the batch was rejected and nothing was written: %w", err)
	}

	if err := artifact.Resolve(staged.Comments, diff.Parse(cached)); err != nil {
		return fmt.Errorf("the batch was rejected and nothing was written:\n%w", err)
	}

	if err := artifact.Save(path, &staged); err != nil {
		return fmt.Errorf("saving the prepared review: %w", err)
	}

	out := fmt.Sprintf("%s staged, %d total\n",
		humanize.Plural(len(b.Comments), "comment"), len(staged.Comments))
	if held > 0 {
		out += humanize.Plural(held, "comment") + " held as draft for the author to rule on\n"
	}

	return write(stdout, out)
}

func showCmd(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errUsageShow
	}

	flag, err := oneOf(args[1:], errUsageShow, "--diff", "--payload", "--threads")
	if err != nil {
		return err
	}

	t, err := target(ctx, args[0])
	if err != nil {
		return err
	}

	path := artifact.Path(t.Store, t.Number)

	r, err := artifact.Load(path)
	if err != nil {
		return fmt.Errorf("loading the prepared review: %w", err)
	}

	// --threads answers the one question a reply needs: which comment id does
	// this conversation hang from. It reads what `get` cached rather than
	// asking GitHub, so it costs nothing and matches what the screen shows.
	if flag == "--threads" {
		var open []threads.Thread
		if err := artifact.LoadThreads(t.Store, r.HeadSHA, &open); err != nil {
			return fmt.Errorf("reading the cached review threads: %w", err)
		}

		return writeJSON(stdout, threads.Replyable(open))
	}

	// --diff is the code the review is about, with each comment marked on the
	// line it anchors to. An agent given a path and a line number has to go and
	// find the change itself, and what it finds is not what the screen shows.
	if flag == "--diff" {
		cached, err := artifact.LoadDiff(t.Store, r.HeadSHA)
		if err != nil {
			return fmt.Errorf("reading the cached diff: %w", err)
		}

		var open []threads.Thread
		if err := artifact.LoadThreads(t.Store, r.HeadSHA, &open); err != nil {
			return fmt.Errorf("reading the cached review threads: %w", err)
		}

		return write(stdout, brief.Diff(diff.Parse(cached), r, open))
	}

	payloadOnly := flag == "--payload"

	// --payload prints exactly what would be sent, so what stays local is
	// inspectable rather than promised.
	if payloadOnly {
		drafts, replies, err := r.Threads()
		if err != nil {
			return fmt.Errorf("building the payload: %w", err)
		}

		return writeJSON(stdout, map[string]any{"threads": drafts, "replies": replies})
	}

	return writeJSON(stdout, r)
}

// contextCmd is one comment with everything around it: the hunk it anchors in,
// the note that never posts, and the conversation it answers. It is what an
// agent asked about a finding needs and what `show` alone cannot give it.
func contextCmd(ctx context.Context, args []string, stdout io.Writer) error {
	const wants = 2

	if len(args) != wants {
		return errUsageContext
	}

	t, err := target(ctx, args[0])
	if err != nil {
		return err
	}

	r, d, open, err := readAll(t)
	if err != nil {
		return err
	}

	out, err := brief.Comment(r, args[1], d, open, 0)
	if err != nil {
		return fmt.Errorf("reading %s: %w", args[1], err)
	}

	return write(stdout, out)
}

// todoCmd prints every comment an agent still owes work on, each with the
// context reading it needs. It is what T in the review screen writes out, so
// the set an agent drains is the same set either way.
func todoCmd(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return errUsageTodo
	}

	t, err := target(ctx, args[0])
	if err != nil {
		return err
	}

	r, d, open, err := readAll(t)
	if err != nil {
		return err
	}

	return write(stdout, brief.Owed(r, d, open))
}

// readAll is the review with what was cached against its head: the diff and the
// open conversations. Three commands need all three and none of them differ in
// how they ask.
func readAll(t get.Target) (*artifact.Review, *diff.Diff, []threads.Thread, error) {
	r, err := artifact.Load(artifact.Path(t.Store, t.Number))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("loading the prepared review: %w", err)
	}

	cached, err := artifact.LoadDiff(t.Store, r.HeadSHA)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("reading the cached diff: %w", err)
	}

	var open []threads.Thread
	if err := artifact.LoadThreads(t.Store, r.HeadSHA, &open); err != nil {
		return nil, nil, nil, fmt.Errorf("reading the cached review threads: %w", err)
	}

	return r, diff.Parse(cached), open, nil
}

func postCmd(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errUsagePost
	}

	opts, err := postFlags(args[1:])
	if err != nil {
		return err
	}

	t, err := target(ctx, args[0])
	if err != nil {
		return err
	}

	path := artifact.Path(t.Store, t.Number)

	r, err := artifact.Load(path)
	if err != nil {
		return fmt.Errorf("loading the prepared review: %w", err)
	}

	//nolint:wrapcheck // guardAnchors' own error already names what failed
	if err := post.Guard(ctx, t.Dir(), t.Remote(), r, stdout); err != nil {
		return err
	}

	if opts.dry {
		//nolint:wrapcheck // DryRun's own error already names what failed
		return post.DryRun(stdout, r)
	}

	handOff, err := postHandOff(ctx, t, r, opts, stdout)
	if err != nil {
		return err
	}

	if err := postNow(ctx, path, r, opts.only, stdout); err != nil || handOff == nil {
		return err
	}

	note, err := handOff()
	if err != nil {
		return fmt.Errorf("the replies posted; handing them off: %w", err)
	}

	return write(stdout, note+"\n")
}

func postNow(ctx context.Context, path string, r *artifact.Review, only string, stdout io.Writer) error {
	if only != "" {
		//nolint:wrapcheck // One's own error already names what failed
		return post.One(ctx, post.GH(), path, r, only, stdout)
	}

	//nolint:wrapcheck // Run's own error already names what failed
	return post.Run(ctx, post.GH(), path, r, stdout)
}

// postHandOff is what follows the post for the todo replies it carries, built
// before the post because posting clears the caches it reads. It is nil when
// there are none or nobody is to get them, and a terminal run that named no
// target is told what happens to them.
func postHandOff(
	ctx context.Context, t get.Target, r *artifact.Review, opts postOptions, stdout io.Writer,
) (func() (string, error), error) {
	posting := r
	if opts.only != "" {
		posting = r.Only(opts.only)
	}

	n, hand := len(posting.TodoReplies()), opts.hand
	if n == 0 {
		hand = tui.HandNobody
	}

	if n > 0 && !opts.handGiven && onATerminal() {
		line := fmt.Sprintf("%s post with no hand-off; --fixes %s hands them on\n",
			humanize.Plural(n, "todo reply", "todo replies"), tui.HandNames())
		if err := write(stdout, line); err != nil {
			return nil, err
		}
	}

	var open []threads.Thread

	if hand == tui.HandLocal {
		if err := artifact.LoadThreads(t.Store, r.HeadSHA, &open); err != nil {
			return nil, fmt.Errorf("reading the cached review threads: %w", err)
		}
	}

	d := tui.Delivery{Store: t.Store, Run: dispatcher(t.Dir())}

	return tui.HandOff(ctx, hand, d, posting, open), nil
}

type postOptions struct {
	dry       bool
	only      string
	hand      tui.Hand
	handGiven bool
}

// postFlags reads post's optional flags. --dry-run takes no company: a dry run
// of one comment is a different command nobody asked for, and guessing which
// was meant would post something.
func postFlags(args []string) (postOptions, error) {
	var o postOptions

	for i := 0; i < len(args); i++ {
		val := ""
		if i+1 < len(args) {
			val = args[i+1]
		}

		switch args[i] {
		case dryRunFlag:
			o.dry = true
		case "--only":
			if val == "" {
				return o, errUsagePost
			}

			o.only = val
			i++
		case "--fixes":
			hand, err := tui.ParseHand(val)
			if err != nil {
				return o, fmt.Errorf("%w: %w", errUsagePost, err)
			}

			o.hand, o.handGiven = hand, true
			i++
		default:
			return o, errUsagePost
		}
	}

	if o.dry && (o.only != "" || o.handGiven) {
		return o, errUsagePost
	}

	return o, nil
}

// inboxLimit is how many pull requests each bucket asks for when the config
// names no limit of its own. A queue longer than this is not a queue, and the
// search costs the same either way.
const inboxLimit = 30

// queue is the review queue: the sections the config names, or the default
// lanes when it names none, with what this laptop holds for each row.
//
// A config that cannot be read is reported and the default lanes are used, so
// a typo in a file leaves a working queue rather than no queue. Every other
// failure here belongs to one bucket and is printed in it.
func queue(ctx context.Context, out io.Writer) ([]inbox.Bucket, map[string]inbox.Known, error) {
	cfg, err := configured(out)
	if err != nil {
		return nil, nil, err
	}

	known := localKnowledge()

	if len(cfg.Sections) > 0 {
		return inbox.Configured(ctx, ".", configSections(cfg), queueLimit(cfg)), known, nil
	}

	lanes, err := defaultLanes(ctx, cfg, out, known)

	return lanes, known, err
}

// defaultLanes reads the searches and then the facts that sort them. Facts that
// cannot be read leave the lanes provisional, said once on out.
func defaultLanes(
	ctx context.Context, cfg *config.Config, out io.Writer, known map[string]inbox.Known,
) ([]inbox.Bucket, error) {
	searched := inbox.Searches(ctx, ".", queueLimit(cfg))

	fetched, err := inbox.Fetch(ctx, ".", inbox.Rows(searched))
	if err != nil {
		if err := write(out, "lanes are provisional: "+humanize.FirstLine(err.Error())+"\n"); err != nil {
			return nil, err
		}
	}

	c := inbox.Context{Viewer: fetched.Viewer, Priority: cfg.PriorityLabels(), Area: inbox.LoadArea()}

	return inbox.Lanes(searched, fetched.Facts, c, known, inbox.Rank), nil
}

// configured reads the config, reporting a file that cannot be read and falling
// back to the built-in buckets: a typo in a file should leave a working queue
// rather than no queue.
//
// The report goes to stderr, because --json puts a document on stdout and a
// warning in front of it is a document nothing can parse. It is read before the
// screen opens, since nothing can be written to a terminal the alternate screen
// owns.
func configured(out io.Writer) (*config.Config, error) {
	cfg, err := loadConfig()
	if err == nil {
		return cfg, nil
	}

	if err := write(out, err.Error()+"\n"); err != nil {
		return nil, err
	}

	return &config.Config{}, nil
}

// planQueue is the same queue as a plan the screen runs itself, one search at a
// time, so it can draw each as it lands. Without sections its buckets are the
// searches the lanes are made from.
func planQueue(cfg *config.Config) []inbox.Bucket {
	if len(cfg.Sections) == 0 {
		return inbox.Plan(queueLimit(cfg))
	}

	return inbox.PlanFor(configSections(cfg), queueLimit(cfg))
}

func queueLimit(cfg *config.Config) int {
	if cfg.Limit <= 0 {
		return inboxLimit
	}

	return cfg.Limit
}

func configSections(cfg *config.Config) []inbox.Section {
	out := make([]inbox.Section, 0, len(cfg.Sections))
	for i := range cfg.Sections {
		out = append(out, inbox.Section{Name: cfg.Sections[i].Name, Query: cfg.Sections[i].Query})
	}

	return out
}

// generatedPatterns is what this repository says it writes by machine, and
// nothing where the config is missing or unreadable.
// Dispatcher runs the configured command over the written-out todo set. It is
// nil where the config names none, and T then writes the file and says where it
// is rather than starting anything.
//
// A review carrying an agent session runs the resume command instead, with
// {session} replaced by it, so the second hand-over reaches the agent that
// already read the diff.
//
// The command's own output goes to a log beside the set, since the screen owns
// the terminal while it runs and a line of an agent's reasoning drawn over the
// frame is worse than none.
func dispatcher(work string) tui.Dispatcher {
	const logPerm = 0o600

	cfg, err := loadConfig()
	if err != nil || len(cfg.Dispatch) == 0 {
		return nil
	}

	start, resume := slices.Clone(cfg.Dispatch), slices.Clone(cfg.Resume)

	return func(ctx context.Context, path, session string) (string, error) {
		argv := start
		if session != "" && len(resume) > 0 {
			argv = withSession(resume, session)
		}

		log := strings.TrimSuffix(path, ".md") + ".log"

		//nolint:gosec // the log sits beside the set this same run wrote
		f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, logPerm)
		if err != nil {
			return "", fmt.Errorf("opening %s: %w", log, err)
		}
		defer f.Close() //nolint:errcheck // the child holds its own handle

		cmd := exec.CommandContext(ctx, argv[0], append(argv[1:], path)...) // #nosec G204 -- the caller's own config
		cmd.Dir = work
		cmd.Stdout, cmd.Stderr = f, f

		if err := cmd.Start(); err != nil {
			return "", fmt.Errorf("running %s: %w", argv[0], err)
		}

		return fmt.Sprintf("%s is reading %s; its output goes to %s", argv[0], path, log), nil
	}
}

// asker is the dispatch configuration's other shape: the same argv, but the
// question is the last argument rather than a set file, and the answer comes
// back on stdout rather than to a log. It runs in the checkout so the agent
// can read around the diff the question is about.
func asker(work string) tui.Asker {
	cfg, err := loadConfig()
	if err != nil || len(cfg.Dispatch) == 0 {
		return nil
	}

	argv := slices.Clone(cfg.Dispatch)

	return func(ctx context.Context, prompt string) (string, error) {
		cmd := exec.CommandContext(ctx, argv[0], append(argv[1:], prompt)...) // #nosec G204 -- the caller's own config
		cmd.Dir = work

		var stderr bytes.Buffer
		cmd.Stderr = &stderr

		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("%s: %w: %s", argv[0], err, strings.TrimSpace(stderr.String()))
		}

		return string(out), nil
	}
}

// errNoSuchAgent is a SECOND_LOOK_AGENT naming no [[agent]] the config knows.
var errNoSuchAgent = errors.New("names no configured agent")

// agentStarter is the configured agent as a session opener: SECOND_LOOK_AGENT
// names which [[agent]] runs, or the first listed. A starter that errors when
// invoked is how a misspelled name is reported at the hand-off rather than
// taking the review down at open.
func agentStarter(dir string) tui.AgentStarter {
	cfg, err := loadConfig()
	if err != nil {
		return nil
	}

	asked := os.Getenv("SECOND_LOOK_AGENT")
	a := cfg.Picked(asked)

	if a == nil {
		if asked == "" {
			return nil
		}

		return func(context.Context, string) (*acp.Session, error) {
			return nil, fmt.Errorf("SECOND_LOOK_AGENT=%q %w", asked, errNoSuchAgent)
		}
	}

	argv := slices.Clone(a.Command)

	return func(ctx context.Context, loadID string) (*acp.Session, error) {
		return acp.Start(ctx, argv, dir, loadID, a.Mode)
	}
}

// draftPrompt is the picked agent's own instruction for T over an empty
// review, or empty to leave the screen's built-in default. It names the same
// [[agent]] agentStarter picked, so SECOND_LOOK_AGENT moves both together.
func draftPrompt() string {
	cfg, err := loadConfig()
	if err != nil {
		return ""
	}

	a := cfg.Picked(os.Getenv("SECOND_LOOK_AGENT"))
	if a == nil {
		return ""
	}

	return a.Draft
}

// agentProbe answers what a recorded session is doing by running the
// configured listing once per ask. It is nil where the config names none, the
// same default the dispatcher keeps: probing is not something to run because a
// review happens to record a session.
func agentProbe() tui.AgentProbe {
	cfg, err := loadConfig()
	if err != nil || len(cfg.ListAgents) == 0 {
		return nil
	}

	argv := slices.Clone(cfg.ListAgents)

	return func(ctx context.Context, session string) (string, error) {
		live, err := agents.List(ctx, argv)
		if err != nil {
			return "", fmt.Errorf("listing the agent's sessions: %w", err)
		}

		one, ok := live[session]
		if !ok {
			return "", nil
		}

		return one.State, nil
	}
}

func generatedPatterns() []string {
	cfg, err := loadConfig()
	if err != nil {
		return nil
	}

	return cfg.Generated
}

// planRules are the reading rules kept for the review's repository, and none
// where the config will not parse.
func planRules(r *artifact.Review) plan.Rules {
	cfg, err := loadConfig()
	if err != nil {
		return plan.Rules{}
	}

	return cfg.PlanRules(r.Owner + "/" + r.Repo)
}

// discoverOptions are the coach's memory and layout, which every review
// screen takes.
func discoverOptions() []tui.Option {
	return []tui.Option{tui.WithLedger(ledger()), tui.WithCoachLayout(coachLayout()), tui.WithVim(vimFields())}
}

// vimFields is the config's vim key, on where it is unset or the file cannot
// be read.
func vimFields() bool {
	cfg, err := loadConfig()
	if err != nil {
		return true
	}

	return cfg.VimFields()
}

// ledger is the coach's local record of tips shown and commands run, under
// $XDG_STATE_HOME. One that cannot be read leaves the coach without a memory
// rather than stopping a review.
func ledger() *coach.Ledger {
	l, err := coach.OpenLedger("second-look")
	if err != nil {
		return nil
	}

	return l
}

// coachLayout is the config's coach key, inline where it is unset or names
// no layout.
func coachLayout() coach.Layout {
	cfg, err := loadConfig()
	if err != nil {
		return coach.Inline
	}

	l, err := coach.ParseLayout(cfg.Coach)
	if err != nil {
		return coach.Inline
	}

	return l
}

func loadConfig() (*config.Config, error) {
	path, err := config.Path()
	if err != nil {
		return nil, fmt.Errorf("reading your config: %w", err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		return nil, fmt.Errorf("reading your config: %w", err)
	}

	tui.UseIcons(cfg.Icons)

	return cfg, nil
}

// threadsCmd prints the conversation queue: the discussions across your open
// pull requests that moved since you last looked, then the ones still waiting on
// you, then the ones waiting on somebody else.
//
// It never writes a read mark. Printing a queue is not reading it, and a run
// that emptied the first bucket by being run would hide the one thing the
// bucket is for.
func threadsCmd(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	asJSON, err := oneOf(args, errUsageThreads, jsonArg)
	if err != nil {
		return err
	}

	// A terminal gets the screen; a pipe or --json gets the text, so an agent
	// and a person run the same command.
	if asJSON != jsonArg && onATerminal() {
		return openQueue(ctx, tabConversations, stdin, stdout)
	}

	queue, err := conversations.Fetch(ctx, ".", conversations.DefaultLimit)
	if err != nil {
		return fmt.Errorf("reading your conversations: %w", err)
	}

	looked, err := loadLooked()
	if err != nil {
		return err
	}

	buckets := conversations.Buckets(queue, looked)

	if asJSON == jsonArg {
		return writeJSON(stdout, buckets)
	}

	//nolint:wrapcheck // Write's own error already names what failed
	return conversations.Write(stdout, buckets, time.Now())
}

func loadLooked() (*conversations.Looked, error) {
	path, err := conversations.LookedPath()
	if err != nil {
		return nil, fmt.Errorf("reading your read conversations: %w", err)
	}

	looked, err := conversations.LoadLooked(path)
	if err != nil {
		return nil, fmt.Errorf("reading your read conversations: %w", err)
	}

	return looked, nil
}

// reviewsCmd lists what is staged under .second-look in this checkout. The
// artifact is deleted when it posts, so everything it prints is unfinished.
func reviewsCmd(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	asJSON, err := oneOf(args, errUsageReviews, jsonArg)
	if err != nil {
		return err
	}

	if asJSON != jsonArg && onATerminal() {
		return openQueue(ctx, tabReviews, stdin, stdout)
	}

	rows, err := staged()
	if err != nil {
		return err
	}

	rows = prepared.Order(rows)

	if asJSON == jsonArg {
		return writeJSON(stdout, rows)
	}

	//nolint:wrapcheck // Write's own error already names what failed
	return prepared.Write(stdout, rows, time.Now())
}

// statusCmd prints the one line a prompt or a shell greeting wants: what the
// queue's last read left unanswered and what is staged on this disk. It reads
// nothing remote, so it can run at every prompt; the conversation count is as
// old as the last refresh and the line says so.
func statusCmd(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return errUsageStatus
	}

	rows, err := staged()
	if err != nil {
		return err
	}

	path, err := conversations.StatusPath()
	if err != nil {
		return fmt.Errorf("reading the queue counts: %w", err)
	}

	last, err := conversations.LoadStatus(path)
	if err != nil {
		return fmt.Errorf("reading the last queue read: %w", err)
	}

	blocked := 0
	for i := range rows {
		if rows[i].Blocked() {
			blocked++
		}
	}

	var parts []string

	switch {
	case last.Unread == 0 && blocked == 0:
		parts = append(parts, "nothing new")
	case last.Unread > 0:
		parts = append(parts, humanize.Plural(last.Unread, "new conversation"))
	}

	if len(rows) == 0 {
		parts = append(parts, "nothing staged")
	} else {
		word := humanize.Plural(len(rows), "staged review")
		if blocked > 0 {
			word += fmt.Sprintf(" · %d blocked", blocked)
		}

		parts = append(parts, word)
	}

	if live := liveAgents(ctx, rows); live != "" {
		parts = append(parts, live)
	}

	if last.Updated.IsZero() {
		parts = append(parts, "the queue has not been read")
	} else {
		parts = append(parts, "queue read "+humanize.Ago(last.Updated, time.Now()))
	}

	return write(stdout, strings.Join(parts, " · ")+"\n")
}

// journalCmd reads the usage journal back: how many sittings it covers, which
// keys and waits it holds, and what each chord leader was followed by. It is
// the answer the parked renderer and keymap decisions are waiting on.
func journalCmd(args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return errUsageJournal
	}

	dir := keyusage.Dir(usageApp)
	if dir == "" {
		return write(stdout, "no journal yet\n")
	}

	sum, err := journal.SummarizeDir(dir)
	if err != nil {
		return fmt.Errorf("reading the journal back: %w", err)
	}

	if err := sum.Write(stdout); err != nil {
		return fmt.Errorf("reading the journal back: %w", err)
	}

	return nil
}

// liveAgents is what the configured listing says of the sessions recorded on
// staged reviews, run fresh rather than read off the snapshot: an agent that
// blocked since the queue last ran is the notification the line exists for.
// It is a local subprocess and it only runs when `agents` is configured, which
// is the opt-in a per-prompt call would otherwise pay for blindly.
func liveAgents(ctx context.Context, rows []prepared.Review) string {
	cfg, err := loadConfig()
	if err != nil || len(cfg.ListAgents) == 0 {
		return ""
	}

	live, err := agents.List(ctx, cfg.ListAgents)
	if err != nil {
		return ""
	}

	waiting, done := 0, 0

	for i := range rows {
		one, ok := live[rows[i].Agent.Session]
		if !ok {
			continue
		}

		switch one.State {
		case agents.Blocked:
			waiting++
		case agents.Done:
			done++
		}
	}

	var out []string
	if waiting > 0 {
		out = append(out, humanize.Plural(waiting, "agent")+" waiting on you")
	}
	if done > 0 {
		out = append(out, humanize.Plural(done, "agent")+" finished")
	}

	return strings.Join(out, " · ")
}

// staleFor is how long a review with nothing postable sits before --stale
// calls it abandoned. Work somebody was writing a week ago is work in
// progress; a file untouched for a month is one nobody is coming back to.
const staleFor = 30 * 24 * time.Hour

// gcCmd throws away what a finished pull request left behind: the review
// staged for one that merged or closed, and every cache no staged review
// points at. A review whose pull request is still open is kept, and so is one
// the forge would not answer for. A review carrying nothing postable is
// unfinished rather than finished, and it goes only under --stale.
func gcCmd(ctx context.Context, args []string, stdout io.Writer) error {
	var dry, stale bool

	for _, a := range args {
		switch a {
		case dryRunFlag:
			dry = true
		case "--stale":
			stale = true
		default:
			return errUsageGC
		}
	}

	rows, err := staged()
	if err != nil {
		return err
	}

	var (
		out     strings.Builder
		dropped int
		now     = time.Now()
	)

	for i := range rows {
		r := &rows[i]
		where := r.Where()

		why, drop, note := gcVerdict(ctx, r, now, stale)
		if note != "" {
			fmt.Fprintf(&out, "kept %s (%s)\n", where, note)
		}

		if !drop {
			continue
		}

		dropped++

		if dry {
			fmt.Fprintf(&out, "would drop %s (%s)\n", where, why)

			continue
		}

		if err := discardKept(r); err != nil {
			return fmt.Errorf("dropping %s: %w", where, err)
		}

		fmt.Fprintf(&out, "dropped %s (%s)\n", where, why)
	}

	if dry {
		fmt.Fprintf(&out, "%s would go; caches not swept under --dry-run\n",
			humanize.Plural(dropped, "staged review"))

		return write(stdout, out.String())
	}

	swept, err := sweepEverywhere()
	if err != nil {
		return err
	}

	fmt.Fprintf(&out, "dropped %s and swept %s\n",
		humanize.Plural(dropped, "staged review"), humanize.Plural(swept, "file"))

	return write(stdout, out.String())
}

// gcVerdict is what one staged review should do under gc: whether to drop it
// and why, and a note when it stays so a person can see why it did.
func gcVerdict(ctx context.Context, r *prepared.Review, now time.Time, stale bool) (string, bool, string) {
	state, err := prstate.Fetch(ctx, ".", r.Repository, r.Number)

	switch {
	case err != nil:
		return "", false, "its state could not be read"
	case state.Merged(), state.Closed():
		return strings.ToLower(state.State), true, ""
	case r.Ready == 0 && !r.Body && now.Sub(r.Modified) > staleFor:
		if !stale {
			return "", false, "untouched " + humanize.Ago(r.Modified, now) + "; --stale drops it"
		}

		return "untouched " + humanize.Ago(r.Modified, now), true, ""
	default:
		return "", false, ""
	}
}

// sweepEverywhere runs the cache sweep over every repository root in the store
// and over this directory, which is where a review staged in a working copy
// keeps its caches.
func sweepEverywhere() (int, error) {
	home, err := artifact.StateHome()
	if err != nil {
		return 0, fmt.Errorf("finding the state store: %w", err)
	}

	all, err := prepared.SweepAll(home)
	if err != nil {
		return 0, fmt.Errorf("sweeping the store: %w", err)
	}

	here, err := prepared.Sweep(".")
	if err != nil {
		return 0, fmt.Errorf("sweeping this directory: %w", err)
	}

	return all + here, nil
}

// staged is every review on disk: the store's, and anything an artifact tree in
// the working directory still holds. The second is a leftover by definition,
// since opening a review moves what it finds into the store, and it lists
// because an unfinished review nobody can see is one that is lost.
func staged() ([]prepared.Review, error) {
	if err := artifact.AdoptHere("."); err != nil {
		return nil, fmt.Errorf("listing the staged reviews: %w", err)
	}

	home, err := artifact.StateHome()
	if err != nil {
		return nil, fmt.Errorf("listing the staged reviews: %w", err)
	}

	rows, err := prepared.All(home)
	if err != nil {
		return nil, fmt.Errorf("listing the staged reviews: %w", err)
	}

	stray, err := prepared.List(".")
	if err != nil && !errors.Is(err, prepared.ErrNoDir) {
		return nil, fmt.Errorf("listing the staged reviews: %w", err)
	}

	for i := range stray {
		stray[i].Stray = true
	}

	return append(rows, stray...), nil
}

// inboxCmd prints the review queue in three buckets. It reads GitHub and
// nothing local, so it works from anywhere with a gh login rather than only
// inside a checkout.
func inboxCmd(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	asJSON, err := oneOf(args, errUsageInbox, jsonArg)
	if err != nil {
		return err
	}

	if asJSON != jsonArg && onATerminal() {
		return openQueue(ctx, tabInbox, stdin, stdout)
	}

	buckets, known, err := queue(ctx, os.Stderr)
	if err != nil {
		return err
	}

	inbox.Attach(buckets, artifact.LoadSizes(), known)

	if asJSON == jsonArg {
		return writeJSON(stdout, buckets)
	}

	//nolint:wrapcheck // Write's own error already names what failed
	return inbox.Write(stdout, buckets, time.Now())
}

// skillCmd prints the agent instructions the binary carries. Printing the
// content rather than a path is the point: a path into an install tree is
// version-pinned and breaks on the next upgrade, so the caller reads it fresh
// every time and there is no copy to go stale.
func skillCmd(args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return errUsageSkill
	}

	return write(stdout, skill.Content)
}

func write(w io.Writer, s string) error {
	if _, err := io.WriteString(w, s); err != nil {
		return fmt.Errorf("writing output: %w", err)
	}

	return nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	// Code quoted into an anchor or a body is full of < and >, and escaping them
	// makes the output unreadable for the person and the agent both.
	enc.SetEscapeHTML(false)

	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("writing JSON: %w", err)
	}

	return nil
}

// target is which pull request a command names and where its state lives.
//
// A bare number takes the review staged in the working directory when there is
// one, so a directory holding nothing but .second-look still answers for it.
func target(ctx context.Context, arg string) (get.Target, error) {
	r, err := parseRef(arg)
	if err != nil {
		return get.Target{}, err
	}

	if r.here() {
		if t, ok := get.Staged(ctx, ".", r.number); ok {
			return t, nil
		}
	}

	t, err := get.Resolve(ctx, ".", r.owner, r.repo, r.number)
	if err == nil {
		return adoptLease(ctx, t), nil
	}

	if r.here() {
		if t, look := get.Lookup(r.number); look == nil {
			return adoptLease(ctx, t), nil
		}
	}

	return get.Target{}, fmt.Errorf("%s: %w", r, err)
}

func prNumber(pr string) (int, error) {
	number, err := strconv.Atoi(strings.TrimPrefix(pr, "#"))
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("%q is %w", pr, errNotAPRNumber)
	}

	return number, nil
}

// oneOf reads at most one flag out of a set, and refuses two at once: a command
// given both --payload and --threads was meant to do one of them.
func oneOf(args []string, usage error, want ...string) (string, error) {
	if len(args) == 0 {
		return "", nil
	}

	if len(args) == 1 && slices.Contains(want, args[0]) {
		return args[0], nil
	}

	return "", usage
}

// rounds reads the diff an earlier head carried, which is what comparing
// against a round the review was already read at needs. The cache answers
// while it holds one; a head the pull request moved past is rebuilt from the
// forge rather than kept.
func rounds(t get.Target) tui.Rounds {
	return func(ctx context.Context, sha string) (*diff.Diff, error) {
		review, err := artifact.Load(artifact.Path(t.Store, t.Number))
		if err != nil {
			return nil, fmt.Errorf("reading the prepared review: %w", err)
		}

		patch, err := get.RoundPatch(ctx, t, review.BaseRef, sha)
		if err != nil {
			return nil, fmt.Errorf("reading the diff that round saw: %w", err)
		}

		return diff.Parse(patch), nil
	}
}

// sharedReader finds the read marks jojo and jj-diff share for the jj changes a pull request's head
// spans in the checkout, if it is a jj repository holding that head: the pull
// request keeps its own marks, and these are read in beside them and written
// back as they change. Without a checkout there is nothing to look in.
func sharedReader(work string) tui.SharedReader {
	if work == "" {
		return nil
	}

	return func(ctx context.Context, head string, _ *diff.Diff) (tui.Sharer, error) {
		marks, err := jjseen.ForHead(ctx, work, head)
		if errors.Is(err, jjseen.ErrNotJJ) || (err == nil && marks == nil) {
			return nil, nil
		}

		if err != nil {
			return nil, fmt.Errorf("finding the jj changes behind %s: %w", short(head), err)
		}

		return marks, nil
	}
}

// commitReader reads the pull request's commits for the screen to order by. It
// fetches nothing: commits the checkout does not hold are named as the reason.
func commitReader(t get.Target) tui.CommitReader {
	return func(ctx context.Context, head string, d *diff.Diff) ([]plan.Commit, string, error) {
		return get.Commits(ctx, t, head, d)
	}
}

// restager prepares the review again against the head the pull request is on
// now, which is what the screen needs when a push lands mid-read.
//
// It moves no working copy, since a tree moved as a side effect of somebody
// else's push is a tree moved without being asked. What get wrote is read back
// off disk rather than returned, so the screen holds exactly what a reopen
// would have given it.
func restager(t get.Target) tui.Restager {
	return func(ctx context.Context) (*tui.Restaged, error) {
		if err := get.Run(ctx, io.Discard, t.Restage()); err != nil {
			return nil, fmt.Errorf("restaging #%d: %w", t.Number, err)
		}

		opened, err := get.Open(ctx, t)
		if err != nil {
			return nil, fmt.Errorf("reading #%d back: %w", t.Number, err)
		}

		reader := blob.Reader{Work: opened.Work, Repo: t.RepoID(), SHA: opened.Review.HeadSHA}

		return &tui.Restaged{
			Review: opened.Review, Diff: opened.Diff, Threads: opened.Threads,
			Read: opened.Read, HeadSHA: opened.Review.HeadSHA,
			Blobs: reader.Read, Search: reader.Grep, Prober: probeFor(ctx, opened.Work, opened.Diff, reader),
		}, nil
	}
}

// reactor leaves an emoji on a comment from inside the review screen. The
// mutation is addressed by node id, so it needs nothing from the checkout but a
// directory to run gh in.
func reactor(t get.Target, did *touched) tui.Reactor {
	return func(ctx context.Context, nodeID, content string, mine bool) error {
		e, ok := react.ByContent(content)
		if !ok {
			return fmt.Errorf("%w: %s", react.ErrNoSuchEmoji, content)
		}

		if err := react.Set(ctx, ghrun.GH(), t.Dir(), nodeID, e, mine); err != nil {
			return fmt.Errorf("reacting: %w", err)
		}

		did.addRef(t.Owner, t.Repo, t.Number)

		return nil
	}
}

// withSession fills the session placeholder in a resume command. It is a
// placeholder rather than a flag second-look knows, because the flag is the
// agent tool's and this repository should not carry its CLI.
func withSession(argv []string, session string) []string {
	out := make([]string, 0, len(argv))
	for _, arg := range argv {
		out = append(out, strings.ReplaceAll(arg, "{session}", session))
	}

	return out
}

// helpText is the short usage for -h and the whole contract for --help, which
// is long enough that a reader who asked for the short one does not want it.
func helpText(arg string) string {
	if arg == "-h" {
		return shortHelp
	}

	return longHelp
}

// slopReader asks slop-strata what the change accrued or paid down, behind the
// first frame; a missing binary or a failed read says nothing either way.
func slopReader(t get.Target, work, head string) tui.SlopRead {
	return func(ctx context.Context) (string, error) {
		base, err := get.MergeBase(ctx, t)
		if err != nil {
			return "", fmt.Errorf("reading the merge base: %w", err)
		}
		//nolint:gosec // slop-strata gets fixed arguments on the review's own checkout.
		out, err := exec.CommandContext(ctx, "slop-strata", "change",
			"--repo", work, "--base", base, "--rev", head, "--json").Output()
		if err != nil {
			return "", fmt.Errorf("running slop-strata: %w", err)
		}
		var payload struct {
			Result struct {
				Reading string `json:"reading"`
			} `json:"result"`
		}
		if err := json.Unmarshal(out, &payload); err != nil {
			return "", fmt.Errorf("reading slop-strata's answer: %w", err)
		}

		return payload.Result.Reading, nil
	}
}
