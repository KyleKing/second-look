// Package tui is the review screen: the diff with the prepared review's
// comments inline, where a person reads a change and decides what to say about
// it before any of it reaches GitHub.
package tui

import (
	"context"

	"github.com/kyleking/aragonite/diff"
	"github.com/kyleking/aragonite/generated"
	"github.com/kyleking/aragonite/seen"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/plan"
	"github.com/kyleking/second-look/internal/threads"
)

// Tree is what the working directory holds for the pull request under review.
//
// A review needs no working copy: the diff, the threads, and the comment id a
// reply carries all come off the API. What a tree adds is reading around the
// change and running it, so this is what the shell key can use and the checkout
// key can offer.
type Tree int

const (
	// TreeOnHead is a checkout standing on the pull request head, where a shell
	// runs against the code the diff describes.
	TreeOnHead Tree = iota
	// TreeElsewhere is a checkout of the same repository standing on something
	// else, which C moves onto the pull request.
	TreeElsewhere
	// TreeNone is no checkout of the repository here. Nothing in the screen
	// conjures one: cloning is a decision rather than a side effect of reading.
	TreeNone
)

// WithTree says where the working copy stands. The default is a checkout on the
// head, which is what a review opened in its own repository has.
func WithTree(t Tree) Option {
	return func(m *Model) { m.tree = t }
}

// Outcome is what the screen was left through, beyond the failure it carries.
type Outcome struct {
	// Checkout reports that C asked for the working copy to be moved onto the
	// pull request. The screen closes first: the move asks about uncommitted
	// work, and two programs cannot own the terminal at once.
	Checkout bool
	// Next reports that the review posted and the reviewer asked for the next
	// one staged. Twenty-five reviews is one sitting, and stopping to find the
	// next row by hand is what makes it feel like twenty-five errands.
	Next bool
	// Parked is the review esc left, for the queue screen to hold.
	Parked *Model
	// Queue reports that a review opened with no queue behind it was left with
	// esc, which asks for the queue rather than the exit.
	Queue bool
}

// Sender posts one comment on its own, outside any review. It is a separate
// seam from Submitter because it is a different request with a different
// consequence: the comment is gone from the prepared review afterwards, and the
// rest of the review is still staged.
type Sender func(ctx context.Context, r *artifact.Review, id string) (string, error)

// Reactor leaves an emoji on a comment, or takes it back when mine says it is
// already yours. It is a seam like the rest: the screen decides what to react
// to and nothing about how the forge is reached.
type Reactor func(ctx context.Context, nodeID, content string, mine bool) error

// WithReactor allows reacting from inside the screen. Without one, the key says
// so rather than appearing to work.
func WithReactor(r Reactor) Option {
	return func(m *Model) { m.reactor = r }
}

// Merger merges the pull request under review. It is a separate seam from
// Submitter because it is a different consequence: a review can be taken back
// by deleting it on GitHub and a merge cannot.
type Merger func(ctx context.Context, r *artifact.Review) (string, error)

// WithMerger allows merging from inside the screen. Without one, the key says
// so rather than appearing to work.
func WithMerger(merge Merger) Option {
	return func(m *Model) { m.merge = merge }
}

// Cleanup switches the checkout onto the pull request's base branch and
// deletes the local head branch, once the review is done with it. It is a
// separate seam from Merger because it leaves the pull request itself
// untouched: this is local housekeeping a reviewer does on their own, not
// something that changes what GitHub has.
type Cleanup func(ctx context.Context, r *artifact.Review) (string, error)

// WithCleanup allows deleting the local branch from inside the screen.
// Without one, the key says so rather than appearing to work.
func WithCleanup(cleanup Cleanup) Option {
	return func(m *Model) { m.cleanup = cleanup }
}

// WithSender allows posting a single comment from inside the screen. Without
// one, the key says so rather than appearing to work.
func WithSender(send Sender) Option {
	return func(m *Model) { m.send = send }
}

// HeadCheck asks the forge what the pull request's head is now. A review opened
// out of the cache is drawn before anything is asked of the network, and this
// runs behind the first frame to say whether what is on screen still stands.
type HeadCheck func(ctx context.Context) (string, error)

// WithHeadCheck verifies the head behind the first frame. Without one the
// screen makes no claim either way, which is what an open that already checked
// is.
func WithHeadCheck(check HeadCheck) Option {
	return func(m *Model) { m.head = check }
}

// SlopRead runs a slop-strata change reading against the checkout the review
// sits on: the accrue/paydown sentence behind the diff's numbers, or empty
// where the binary or the reading is absent.
type SlopRead func(ctx context.Context) (string, error)

// WithSlop asks for the reading behind the first frame and says it when it
// lands; without one the screen says nothing either way.
func WithSlop(read SlopRead) Option {
	return func(m *Model) { m.slop = read }
}

// Restaged is a review prepared again against the head the pull request is on
// now: the diff its comments anchor to, the conversations open on it, and the
// hunks an earlier pass had already read. Blobs and Prober re-read context and
// checkers at the new head; a restage that carries neither leaves the screen
// without the old head's copies.
type Restaged struct {
	Review    *artifact.Review
	Diff      *diff.Diff
	Commits   []plan.Commit
	NoCommits string
	Threads   []threads.Thread
	Read      *seen.Set
	// Shared is jojo's record for the new head, already imported into Read,
	// nil where there is none.
	Shared  Sharer
	HeadSHA string
	Blobs   Blobs
	Search  HeadSearch
	Prober  Prober
}

// Restager prepares the review again against the current head. It moves no
// working copy: where the tree is standing is the reader's decision rather than
// a side effect of a push landing mid-read.
type Restager func(ctx context.Context) (*Restaged, error)

// WithRestage lets the screen take a head that moved without being reopened.
// Without one, the key names the shell command that does it.
func WithRestage(r Restager) Option {
	return func(m *Model) { m.restage = r }
}

// Opener shows the pull request in a browser. It reads nothing back: what the
// screen wants is for the page to be open, and whether anyone looked at it is
// not something a terminal can find out.
type Opener func(ctx context.Context, r *artifact.Review) error

// Dispatcher hands the written-out todo set to an agent. It is given the file
// holding the set and the agent session the review already carries, and answers
// with the one line the footer shows.
//
// The session is empty on the first hand-over. What a second one does with it
// is the caller's: a tool that can resume gets the id, and one that cannot
// starts again.
type Dispatcher func(ctx context.Context, path, session string) (string, error)

// WithDispatcher lets T run an agent over the todo set. Without one, T still
// writes the set out and names the file, because starting an agent is not
// something to do on a keystroke nobody configured.
func WithDispatcher(d Dispatcher) Option {
	return func(m *Model) { m.dispatcher = d }
}

// AgentProbe answers what the session recorded on the review is doing, in the
// tool's own word: blocked, busy, or done. Empty is a session the listing no
// longer names, which is an ended run rather than an answer.
type AgentProbe func(ctx context.Context, session string) (string, error)

// WithAgentProbe lets the title say what the agent working the review is
// doing. Without one it says nothing, which is also what a review with no
// session recorded gets.
func WithAgentProbe(p AgentProbe) Option {
	return func(m *Model) { m.agentProbe = p }
}

// WithOpener allows o to open the pull request in a browser. Without one, the
// key says so rather than appearing to work.
func WithOpener(open Opener) Option {
	return func(m *Model) { m.browser = open }
}

// WithGenerated names what this repository writes by machine, beyond the
// built-in patterns. Those files are grouped last, folded, and counted rather
// than read, since what matters about one is that it moved and by how much.
func WithGenerated(patterns []string) Option {
	return func(m *Model) { m.made = generated.New(patterns) }
}

// WithCommits orders the review by its commits where they are clean, with why
// there are none where the change has some.
func WithCommits(list []plan.Commit, why string) Option {
	return func(m *Model) { m.commits, m.noCommits = list, why }
}

// CommitReader reads the commits behind the diff at head, with the hunks each
// wrote and, where there are none to use, why. It runs behind the first frame.
type CommitReader func(ctx context.Context, head string, d *diff.Diff) ([]plan.Commit, string, error)

// WithCommitReader orders the review by its commits once they are read. Without
// one the screen keeps what WithCommits gave it.
func WithCommitReader(r CommitReader) Option {
	return func(m *Model) { m.commitReader = r }
}

// WithPlanRules applies the reading rules kept for the repository under review.
func WithPlanRules(r plan.Rules) Option {
	return func(m *Model) { m.rules = r }
}

// Blobs reads a file as it reads after the change, by path, so a hunk can be
// drawn with more of the file around it than the patch carried.
type Blobs func(ctx context.Context, path string) ([]string, error)

// WithBlobs allows + and - to grow the context around a hunk. Without one, the
// keys say so rather than appearing to work.
func WithBlobs(read Blobs) Option {
	return func(m *Model) { m.blob = read }
}
