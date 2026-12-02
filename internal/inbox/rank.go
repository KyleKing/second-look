package inbox

import (
	"cmp"
	"slices"
	"time"

	"github.com/kyleking/second-look/internal/artifact"
)

// Known is what this laptop holds about a pull request, read off disk so that
// ordering a queue costs no API call.
type Known struct {
	Judgement
	// Stack is the chain of open pull requests this row belongs to, if any.
	Stack Stack `json:"stack,omitzero"`
	// Reviewed is a prepared review for it under .second-look or the user
	// config directory, which is the closest thing to "you have started this"
	// that a search result can be matched against.
	Reviewed bool `json:"reviewed,omitempty"`
	// Ready, Draft, and Replies are what a review staged here holds, which is
	// how far into it the last sitting got.
	Ready   int `json:"ready,omitempty"`
	Draft   int `json:"draft,omitempty"`
	Replies int `json:"replies,omitempty"`
	// Started is a staged review someone has worked in: a comment of any
	// status, a body, or a hunk marked read. One only fetched ahead is not.
	Started bool `json:"started,omitempty"`
	// Added and Removed are how many lines of the diff changed code. They are
	// shown and never sorted on.
	Added   int `json:"added,omitempty"`
	Removed int `json:"removed,omitempty"`
}

// Holds reports whether the staged review carries any comments, which is what
// sets a review underway apart from one only ever staged.
func (k Known) Holds() bool { return k.Ready+k.Draft+k.Replies > 0 }

// WorthMeasuring is the bucket size at which every row's line counts are fetched.
// A shorter bucket is measured only on the rows the cursor rests on.
const WorthMeasuring = 20

// Recall drops a size read at another update time, and answers every row already
// fetched, including one that changed no code, so it is not fetched again.
func Recall(items []PullRequest, sizes artifact.Sizes, known map[string]Known) map[string]bool {
	asked := make(map[string]bool, len(items))

	for i := range items {
		p := &items[i]
		key := artifact.PRKey(p.Repository, p.Number)

		was, ok := sizes[key]
		if !ok || !was.Updated.Equal(p.Updated) {
			continue
		}

		asked[key] = true

		k := known[key]

		if k.Added == 0 && k.Removed == 0 {
			k.Added, k.Removed = was.Added, was.Removed
		}

		known[key] = k
	}

	return asked
}

// Rank orders a lane the way triage goes rather than the way a feed does.
//
// A draft sinks whatever else it is, since nobody is waiting on it. A started
// review comes next, because finishing one costs less than beginning one. Then a priority label, then a row you are
// the only human asked to review, then one touching the area of the pull
// request you opened last,
// and last the oldest, since a pull request that has waited a week has waited
// longer than one from this morning. The line count orders nothing: it is
// drawn beside the row for a reader to weigh.
func Rank(items []PullRequest, known func(*PullRequest) Known) {
	slices.SortStableFunc(items, func(a, b PullRequest) int {
		ka, kb := known(&a), known(&b)

		return cmp.Or(
			cmp.Compare(sinks(&a), sinks(&b)),
			cmp.Compare(started(ka), started(kb)),
			cmp.Compare(first(ka.Priority), first(kb.Priority)),
			cmp.Compare(first(ka.Alone), first(kb.Alone)),
			cmp.Compare(first(ka.Area), first(kb.Area)),
			opened(&a).Compare(opened(&b)),
		)
	})
}

// first is 0 for a signal that is set, so it sorts ahead.
func first(set bool) int {
	if set {
		return 0
	}

	return 1
}

func opened(p *PullRequest) time.Time {
	if p.Created.IsZero() {
		return p.Updated
	}

	return p.Created
}

// sinks is 1 for a draft, which is not waiting on anybody.
func sinks(p *PullRequest) int {
	if p.Draft {
		return 1
	}

	return 0
}

func started(k Known) int {
	if k.Started {
		return 0
	}

	return 1
}

// Attach orders every bucket the way the screen does and records on each row
// what this laptop already knows about it, so a queue read through a pipe
// arrives in the order the rows are worth doing.
func Attach(buckets []Bucket, sizes artifact.Sizes, known map[string]Known) {
	at := func(p *PullRequest) Known {
		return known[artifact.PRKey(p.Repository, p.Number)]
	}

	for i := range buckets {
		Recall(buckets[i].Items, sizes, known)
		Arrange(buckets[i].Items, at, Rank)

		for j := range buckets[i].Items {
			p := &buckets[i].Items[j]
			p.Known = at(p)
		}
	}
}
