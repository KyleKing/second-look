// Package retro sets what an agent staged against what its author posted, and
// what the pull request's readers did about it, so the way comments are
// drafted can be corrected from evidence.
package retro

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/history"
	"github.com/kyleking/second-look/internal/threads"
)

// statusLater is the status of a comment held for after the review.
const statusLater = "later"

// What became of a staged comment.
const (
	Added     = "added"
	Discarded = "discarded"
	Edited    = "edited"
	Later     = "later"
	Skipped   = "skipped"
	Unchanged = "unchanged"
)

// Reply is one comment on a thread after the posted one.
type Reply struct {
	Author string `json:"author"`
	Body   string `json:"body"`
}

// Thread is what GitHub holds for a posted comment.
type Thread struct {
	Resolved bool    `json:"resolved"`
	Outdated bool    `json:"outdated,omitempty"`
	Replies  []Reply `json:"replies,omitempty"`
}

// Row is one comment's story. Thread is nil for a comment that never posted,
// and for one GitHub no longer shows, and Unread says which.
type Row struct {
	Repository string    `json:"repository"`
	Number     int       `json:"number"`
	Kind       string    `json:"kind"`
	ReviewID   int64     `json:"review_id,omitempty"`
	At         time.Time `json:"at"`

	ID         string          `json:"id"`
	Path       string          `json:"path,omitempty"`
	Line       int             `json:"line,omitempty"`
	Reply      bool            `json:"reply,omitempty"`
	Outcome    string          `json:"outcome"`
	StagedBody string          `json:"staged_body,omitempty"`
	Body       string          `json:"body,omitempty"`
	SkipReason string          `json:"skip_reason,omitempty"`
	Note       string          `json:"note,omitempty"`
	Turns      []artifact.Turn `json:"turn,omitempty"`

	Thread *Thread `json:"thread,omitempty"`
	Unread string  `json:"unread,omitempty"`
}

// Filter narrows the records read. A zero Number matches every pull request.
type Filter struct {
	Since  time.Time
	Owner  string
	Repo   string
	Number int
}

// ThreadSource reads the review threads on one pull request.
type ThreadSource func(ctx context.Context, owner, repo string, number int) ([]threads.Thread, error)

// Collect reads the history and answers a row per comment, asking src once for
// each pull request that has a comment which posted.
func Collect(ctx context.Context, f Filter, src ThreadSource) ([]Row, error) {
	recs, err := history.Load(f.Since)
	if err != nil {
		return nil, fmt.Errorf("loading the history: %w", err)
	}

	cache := map[string]fetched{}

	var rows []Row

	for i := range recs {
		rec := &recs[i]
		r := rec.Review

		if f.Number != 0 && (r.Number != f.Number || !strings.EqualFold(r.Owner+"/"+r.Repo, f.Owner+"/"+f.Repo)) {
			continue
		}

		cs := rec.Comments()
		for j := range cs {
			c := &cs[j]
			row := rowOf(rec, c)

			if posted(row.Outcome) {
				attach(ctx, &row, c, cache, src)
			}

			rows = append(rows, row)
		}
	}

	return rows, nil
}

func posted(outcome string) bool {
	return outcome == Added || outcome == Edited || outcome == Unchanged
}

func rowOf(rec *history.Record, c *artifact.Comment) Row {
	r := rec.Review

	return Row{
		Repository: r.Owner + "/" + r.Repo, Number: r.Number,
		Kind: rec.Posted.Kind, ReviewID: rec.Posted.ID, At: rec.Posted.At,
		ID: c.ID, Path: c.Path, Line: c.Line, Reply: c.InReplyTo != 0,
		Outcome: outcome(rec.Posted.Kind, c), StagedBody: c.StagedBody, Body: c.Body,
		SkipReason: c.SkipReason, Note: c.Note, Turns: c.Turns,
	}
}

func outcome(kind string, c *artifact.Comment) string {
	switch {
	case c.Status == artifact.StatusSkip:
		return Skipped
	case c.Status == statusLater:
		return Later
	case kind == history.KindDiscarded:
		return Discarded
	case c.StagedBody == "":
		return Added
	case sameText(c.Body, c.StagedBody):
		return Unchanged
	default:
		return Edited
	}
}

type fetched struct {
	threads []threads.Thread
	err     error
}

func attach(ctx context.Context, row *Row, c *artifact.Comment, cache map[string]fetched, src ThreadSource) {
	key := fmt.Sprintf("%s#%d", row.Repository, row.Number)

	got, ok := cache[key]
	if !ok {
		owner, repo, _ := strings.Cut(row.Repository, "/")
		got.threads, got.err = src(ctx, owner, repo, row.Number)
		cache[key] = got
	}

	if got.err != nil {
		row.Unread = got.err.Error()

		return
	}

	t, mine := find(got.threads, c)
	if t == nil {
		return
	}

	row.Thread = &Thread{Resolved: t.Resolved, Outdated: t.Outdated}

	for _, n := range t.Notes[mine+1:] {
		row.Thread.Replies = append(row.Thread.Replies, Reply{Author: n.Author, Body: n.Body})
	}
}

// find is the thread a posted comment started or joined and the index of the
// comment inside it, or nil where GitHub shows no such thread.
func find(ts []threads.Thread, c *artifact.Comment) (*threads.Thread, int) {
	if c.InReplyTo != 0 {
		t := threads.For(ts, c.InReplyTo)
		if t == nil {
			return nil, 0
		}

		for i := 1; i < len(t.Notes); i++ {
			if sameText(t.Notes[i].Body, c.Body) {
				return t, i
			}
		}

		return nil, 0
	}

	for i := range ts {
		if len(ts[i].Notes) > 0 && ts[i].Path == c.Path && sameText(ts[i].Notes[0].Body, c.Body) {
			return &ts[i], 0
		}
	}

	return nil, 0
}

func sameText(a, b string) bool {
	norm := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

	return norm(a) == norm(b)
}
