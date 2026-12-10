package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kyleking/second-look/internal/config"
	"github.com/kyleking/second-look/internal/get"
	"github.com/kyleking/second-look/internal/inbox"
	"github.com/kyleking/second-look/internal/snapshot"
	"github.com/kyleking/second-look/internal/tui"
)

// The three queues, in the order the strip shows them and the digits pick them.
// The inbox comes first because it is what to read when nothing else is
// pressing, and what is staged here comes last because it is work already
// started rather than work to find.
const (
	tabInbox = iota
	tabConversations
	tabReviews
)

// queueTabs is the queue's tabs as `second-look keys` knows them, where the
// screen itself fills in rows and loaders.
func queueTabs() []tui.Tab {
	return []tui.Tab{{Name: wordInbox}, {Name: wordConversations}, {Name: wordStaged, Go: stagedGo}}
}

// stagedGo is the staged tab's palette commands: the cleanup :clean runs,
// split by whether reviews gone stale go with the finished ones.
var stagedGo = []tui.GoKey{
	{Key: "clean", What: "clean finished reviews", Act: tui.ActClean},
	{Key: "clean stale", What: "clean finished reviews and stale empties too", Act: tui.ActCleanStale},
}

// openQueue is the queue screen: three tabs over one cursor, one filter
// vocabulary, and one set of movement keys.
//
// They were three programs, which meant three commands to remember and no way
// to go from a pull request waiting on you to the conversation on it without
// leaving and starting again. Every tab starts when the screen opens, so
// each count is in the strip before its tab is looked at.
func openQueue(ctx context.Context, at int, stdin io.Reader, stdout io.Writer, parked ...*tui.Model) error {
	var where tui.Resume

	snaps := openSnapshots()

	for {
		next, left, err := queueOnce(ctx, snaps, at, where, stdin, stdout, parked...)
		parked = nil
		if err != nil || next < 0 {
			// Leaving the sitting hands back every checkout it claimed. A
			// warning written next to the error keeps both honest.
			return errors.Join(err, releaseClaims(stdout))
		}

		at, where = next, left
	}
}

// queueOnce draws the screen and performs whatever it was left for. It returns
// the tab to come back to and where every tab was left, or -1 when the session
// is over: reviewing, replying, and opening a staged review all end in the
// review screen, which is where the rest of the work happens.
func queueOnce(
	ctx context.Context, snaps *snapshot.Store, at int, where tui.Resume, stdin io.Reader, stdout io.Writer,
	parked ...*tui.Model,
) (int, tui.Resume, error) {
	in, th, rv, err := queueScreens(ctx, snaps)
	if err != nil {
		return -1, where, err
	}

	list := tui.NewTabs([]tui.Tab{
		in.tab(),
		{
			Name:     wordConversations,
			Sections: th.sections, Act: th.act, State: th.state,
			Hints: threadsHints, Help: threadsHelp, Loader: th,
			Badge: th.badge, Columns: th.columns, Rules: threadsRules(),
		},
		{
			Name:     wordStaged,
			Sections: rv.sections, Act: rv.act, State: rv.state,
			Hints: reviewsHints, Help: reviewsHelp, Loader: rv, Rest: rv.restedOn,
			Badge: rv.badge, Columns: rv.columns, Go: stagedGo, Rules: reviewsRules(),
		},
	}, at).
		WithLabeling(labeling(".")).
		WithLedger(ledger()).
		WithFocusNote(func(repo string) tea.Cmd { return cloneNote(ctx, repo) }).
		WithFocusChange(func(from, _ string) tea.Cmd { return releaseClaim(from) })
	list.Restore(where)

	// opened is the review the shell last drew, which is what a checkout or a
	// post asking for the next one is performed against. log is what those
	// posts wrote, held back until the alternate screen gives the terminal up.
	var (
		opened get.Target
		log    strings.Builder
		did    touched
	)

	rec, seen := openUsage()
	defer rec.Close() //nolint:errcheck // a usage log that failed to close lost nothing the queue needs

	shell := tui.NewShell(ctx, list, func() tui.Reviewer {
		r, ok := chosen(in, rv)
		if !ok {
			return nil
		}

		return func(ctx context.Context) (*tui.Model, error) {
			t, err := get.Resolve(ctx, ".", r.owner, r.repo, r.number)
			if err != nil {
				return nil, fmt.Errorf("opening %s: %w", r, err)
			}

			opened = adoptLease(ctx, t)

			return reviewScreen(ctx, opened, &log, 0, &did, willing, &log)
		}
	}).WithUsage(rec, seen)
	for _, m := range parked {
		shell.Park(m)
	}

	out, runErr := tui.RunShell(shell)

	// The marks are worth keeping even when an action failed: what was read was
	// still read.
	if err := th.save(); err != nil {
		return -1, where, err
	}

	if err := write(stdout, log.String()); err != nil {
		return -1, where, err
	}

	if runErr != nil {
		return -1, where, fmt.Errorf("reading your queue: %w", runErr)
	}

	left := list.Where()

	if out.Checkout || out.Next {
		err := afterReview(ctx, opened, out, stdin, stdout, 0, &did)
		did.evict(snaps)

		return list.Tab(), left, err
	}

	next, err := afterQueue(ctx, list.Tab(), in, th, rv, stdin, stdout, &did)
	did.evict(snaps)

	return next, left, err
}

// queueScreens builds the three tabs' screens. The inbox and the staged list
// read the config, which has nowhere to be reported once the alternate screen is
// up, so a config that will not read stops here.
func queueScreens(ctx context.Context, snaps *snapshot.Store) (*inboxScreen, *threadsScreen, *reviewsScreen, error) {
	cfg, err := configured(os.Stderr)
	if err != nil {
		return nil, nil, nil, err
	}

	in := &inboxScreen{
		ctx:        ctx,
		snaps:      snaps,
		configured: len(cfg.Sections) > 0,
		work:       cfg.IsWork,
		ahead:      keepAhead(cfg),
		priority:   cfg.PriorityLabels(),
		plan:       func() []inbox.Bucket { return planQueue(cfg) },
		seen:       map[string]bool{},
	}

	th, err := newThreadsScreen(ctx, snaps)
	if err != nil {
		return nil, nil, nil, err
	}

	th.seen = in.seen

	rows, err := staged()
	if err != nil {
		return nil, nil, nil, err
	}

	rv := &reviewsScreen{
		ctx:   ctx,
		rows:  rows,
		here:  currentRepo(ctx),
		head:  currentHead(ctx),
		probe: cfg.ListAgents,
	}

	return in, th, rv, nil
}

// chosen is the row the queue was left on when it was left to read one, taken
// rather than read: what stays behind is what the screen is asked about next,
// and a row already opened is not a row to open again.
func chosen(in *inboxScreen, rv *reviewsScreen) (ref, bool) {
	var r ref

	switch {
	case rv.open != nil:
		r = *rv.open
		rv.open = nil
	case in.next != nil && in.next.act == tui.ActChoose:
		r = in.next.at
		in.next = nil
	default:
		return ref{}, false
	}

	if in.seen == nil {
		in.seen = map[string]bool{}
	}

	in.seen[r.String()] = true

	return r, true
}

// keepAhead is how many reviews the queue stages in front of the cursor. An
// unset config gets the built-in number and a zero turns it off.
func keepAhead(cfg *config.Config) int {
	if cfg.Prefetch == nil {
		return howManyAhead
	}

	return max(0, *cfg.Prefetch)
}

// afterQueue runs whatever the screen closed for, then says which tab to come
// back to. Only one can be set: the screen quits on the action that sets it.
//
// Reading a review is not here: it opens inside the same program and comes back
// to the queue that chose it. What is left needs the terminal given back, for a
// question on stdin or an editor.
func afterQueue(
	ctx context.Context, at int, in *inboxScreen, th *threadsScreen, rv *reviewsScreen,
	stdin io.Reader, stdout io.Writer, did *touched,
) (int, error) {
	switch {
	case rv.move != nil:
		return at, checkoutRef(ctx, *rv.move, stdin, stdout)
	case rv.clean != nil:
		var args []string
		if *rv.clean {
			args = append(args, "--stale")
		}

		return at, gcCmd(ctx, args, stdout)
	case th.reply != nil:
		return at, answer(ctx, th.reply, th.repo, stdin, stdout)
	case in.next == nil:
		return -1, nil
	}

	// A checkout that could not move or an editor closed empty is not a reason
	// to lose the queue, so the failure is reported and the screen comes back.
	done, err := perform(ctx, in.next, stdin, stdout, did)
	if err != nil {
		return -1, err
	}

	// C is the queue's way to work on a pull request, so a checkout that moved
	// opens the review it moved for rather than dropping back to the list.
	if done && in.next.act == tui.ActCheckout {
		r := in.next.at

		t, err := get.Resolve(ctx, ".", r.owner, r.repo, r.number)
		if err != nil {
			return at, fmt.Errorf("opening %s: %w", r, err)
		}

		if err := openReview(ctx, adoptLease(ctx, t), stdin, stdout, 0); err != nil {
			return at, err
		}
	}

	return at, nil
}
