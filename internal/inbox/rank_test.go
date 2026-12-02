package inbox_test

import (
	"strings"
	"testing"
	"time"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/inbox"
)

// The order is what triage wants: drafts under everything, then what you have
// started, then a priority label, a review only you were asked for, and the
// area of the pull request opened last, and finally whichever has waited
// longest. The line count orders nothing.
func TestRank(t *testing.T) {
	t.Parallel()

	at := func(days int) time.Time {
		return time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -days)
	}

	items := []inbox.PullRequest{
		{Repository: "o/fresh", Number: 1, Created: at(1)},
		{Repository: "o/stale", Number: 2, Created: at(9)},
		{Repository: "o/draft", Number: 3, Created: at(30), Draft: true},
		{Repository: "o/started", Number: 4, Created: at(2)},
		{Repository: "o/area", Number: 5, Created: at(3)},
		{Repository: "o/alone", Number: 6, Created: at(4)},
		{Repository: "o/urgent", Number: 7, Created: at(1)},
		{Repository: "o/big", Number: 8, Created: at(8)},
	}

	known := map[int]inbox.Known{
		4: {Reviewed: true, Started: true},
		5: {Judgement: inbox.Judgement{Area: true}},
		6: {Judgement: inbox.Judgement{Alone: true}},
		7: {Judgement: inbox.Judgement{Priority: true}},
		8: {Reviewed: true, Added: 9000},
	}

	inbox.Rank(items, func(p *inbox.PullRequest) inbox.Known { return known[p.Number] })

	want := []string{"o/started", "o/urgent", "o/alone", "o/area", "o/stale", "o/big", "o/fresh", "o/draft"}

	for i, name := range want {
		if items[i].Repository != name {
			t.Errorf("row %d is %s, want %s (order: %s)", i, items[i].Repository, name, names(items))

			break
		}
	}
}

// Every other order must be total and stable, so a second pass over the same
// input draws the same rows in the same spots.
func TestOrders(t *testing.T) {
	t.Parallel()

	at := func(days int) time.Time {
		return time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -days)
	}

	fixture := func() []inbox.PullRequest {
		return []inbox.PullRequest{
			{Repository: "o/fresh", Number: 1, Updated: at(1)},
			{Repository: "o/stale", Number: 2, Updated: at(9)},
			{Repository: "a/first", Number: 6, Updated: at(5)},
		}
	}

	by := func(*inbox.PullRequest) inbox.Known { return inbox.Known{} }

	for _, tc := range []struct {
		name  string
		order inbox.Order
		first string
	}{
		{name: "by age", order: inbox.ByAge, first: "o/stale"},
		{name: "by repository", order: inbox.ByRepository, first: "a/first"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			first := fixture()
			tc.order(first, by)

			if first[0].Repository != tc.first {
				t.Errorf("first row is %s, want %s (order: %s)", first[0].Repository, tc.first, names(first))
			}

			second := fixture()
			tc.order(second, by)

			for i := range first {
				if first[i].Repository != second[i].Repository {
					t.Errorf("row %d is %s on one pass and %s on another, want a stable order",
						i, first[i].Repository, second[i].Repository)
				}
			}
		})
	}
}

func names(items []inbox.PullRequest) string {
	var out strings.Builder
	for i := range items {
		out.WriteString(items[i].Repository + " ")
	}

	return out.String()
}

// A pushed row drops its size, and a diff that changed no code is not fetched again.
func TestRecallTakesOnlyTheSizesStillAboutTheseRows(t *testing.T) {
	t.Parallel()

	was := time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC)
	now := was.AddDate(0, 0, 1)

	items := []inbox.PullRequest{
		{Repository: "o/still", Number: 1, Updated: was},
		{Repository: "o/pushed", Number: 2, Updated: now},
		{Repository: "o/unseen", Number: 3, Updated: was},
		{Repository: "o/staged", Number: 4, Updated: was},
		{Repository: "o/layout", Number: 5, Updated: was},
	}

	sizes := artifact.Sizes{
		"o/still#1":  {Updated: was, Size: artifact.Size{Added: 12}},
		"o/pushed#2": {Updated: was, Size: artifact.Size{Added: 70}},
		"o/staged#4": {Updated: was, Size: artifact.Size{Added: 33}},
		"o/layout#5": {Updated: was},
	}

	// A staged review's own size is read from the head it was staged at, so the
	// queue's cache does not overwrite it.
	known := map[string]inbox.Known{"o/staged#4": {Reviewed: true, Added: 5}}

	asked := inbox.Recall(items, sizes, known)

	for _, tc := range []struct {
		key   string
		added int
		ask   bool
	}{
		{key: "o/still#1", added: 12, ask: true},
		{key: "o/pushed#2"},
		{key: "o/unseen#3"},
		{key: "o/staged#4", added: 5, ask: true},
		{key: "o/layout#5", ask: true},
	} {
		if got := known[tc.key]; got.Added != tc.added {
			t.Errorf("%s is %+v, want %d added", tc.key, got, tc.added)
		}

		if asked[tc.key] != tc.ask {
			t.Errorf("%s was asked %v, want %v", tc.key, asked[tc.key], tc.ask)
		}
	}
}
