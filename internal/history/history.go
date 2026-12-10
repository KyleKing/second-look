// Package history keeps what became of each review: the comments as they went
// out or were thrown away, in one place for every repository, so a later pass
// can ask what the author changed of what an agent staged.
package history

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/kyleking/second-look/internal/artifact"
)

// The kinds of record.
const (
	KindReview    = "review"
	KindComment   = "comment"
	KindDiscarded = "discarded"
)

const (
	dirMode  = 0o750
	fileMode = 0o600
)

// Record is one review as it left the staging area.
type Record struct {
	Posted Meta             `toml:"posted"`
	Review *artifact.Review `toml:"review"`
}

// Meta says what the record is and when it happened.
type Meta struct {
	// ID is the databaseId of what posted: the review for a whole review, the
	// comment for one sent on its own. A discarded record has none.
	ID     int64  `toml:"id"`
	NodeID string `toml:"node_id,omitempty"`
	Kind   string `toml:"kind"`
	// Comment is the staged id of the one comment a record of kind comment
	// stands for, because the review it was copied from still held the rest.
	Comment string    `toml:"comment,omitempty"`
	At      time.Time `toml:"at"`
}

// Comments is the comments this record speaks for.
func (rec *Record) Comments() []artifact.Comment {
	if rec.Posted.Comment == "" {
		return rec.Review.Comments
	}

	if c := rec.Review.Find(rec.Posted.Comment); c != nil {
		return []artifact.Comment{*c}
	}

	return nil
}

// Marshal encodes a record the way every copy of it is written.
func Marshal(rec Record) ([]byte, error) {
	body, err := toml.Marshal(rec)
	if err != nil {
		return nil, fmt.Errorf("encoding the record: %w", err)
	}

	return body, nil
}

// Save writes the record under the user state directory. A local review has no
// pull request to be about and is left out.
func Save(rec Record) error {
	r := rec.Review
	if r == nil || r.Local {
		return nil
	}

	host := r.Host
	if host == "" {
		host = "github.com"
	}

	dir, err := artifact.HistoryDir(host, r.Owner, r.Repo)
	if err != nil {
		return fmt.Errorf("finding the history: %w", err)
	}

	body, err := Marshal(rec)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}

	name := fmt.Sprintf("pr-%d-%d.toml", r.Number, rec.Posted.ID)
	if rec.Posted.Kind == KindDiscarded {
		name = fmt.Sprintf("pr-%d-discarded-%d.toml", r.Number, rec.Posted.At.UnixNano())
	}

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, body, fileMode); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}

	return nil
}

// Discarded records a review thrown away unposted. One that held nothing to
// learn from is not worth a file.
func Discarded(r *artifact.Review) error {
	if len(r.Comments) == 0 && strings.TrimSpace(r.Body) == "" {
		return nil
	}

	return Save(Record{
		Posted: Meta{Kind: KindDiscarded, At: time.Now().UTC()},
		Review: r,
	})
}

// Load reads every record at or after since, oldest first. A file that will not
// parse is an error rather than a gap in the answer.
func Load(since time.Time) ([]Record, error) {
	home, err := artifact.HistoryHome()
	if err != nil {
		return nil, fmt.Errorf("finding the history: %w", err)
	}

	var out []Record

	err = filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		case d.IsDir() || filepath.Ext(path) != ".toml":
			return nil
		}

		raw, err := os.ReadFile(path) //nolint:gosec // a file this package wrote under the history directory
		if err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}

		var rec Record
		if err := toml.Unmarshal(raw, &rec); err != nil {
			return fmt.Errorf("parsing %s: %w", path, err)
		}

		if rec.Review != nil && !rec.Posted.At.Before(since) {
			out = append(out, rec)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading the history: %w", err)
	}

	sortByTime(out)

	return out, nil
}

func sortByTime(recs []Record) {
	slices.SortStableFunc(recs, func(a, b Record) int { return a.Posted.At.Compare(b.Posted.At) })
}
