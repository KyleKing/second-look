// Package later keeps the follow-up list: comments the author set aside while
// reviewing, to deal with after. It lives in one file in the user state
// directory, so posting, discarding, and gc never reach it.
package later

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/kyleking/second-look/internal/artifact"
)

// ErrNoSuchEntry is an id the list does not hold.
var ErrNoSuchEntry = errors.New("no follow-up has that id")

const (
	idLength = 7
	dirMode  = 0o750
	fileMode = 0o600
)

// Entry is one comment set aside for later.
type Entry struct {
	ID         string    `json:"id"               toml:"id"`
	Repository string    `json:"repository"       toml:"repository"`
	Number     int       `json:"number"           toml:"number"`
	Comment    string    `json:"comment"          toml:"comment"`
	Path       string    `json:"path,omitempty"   toml:"path,omitempty"`
	Line       int       `json:"line,omitempty"   toml:"line,omitempty"`
	Anchor     string    `json:"anchor,omitempty" toml:"anchor,omitempty"`
	Body       string    `json:"body"             toml:"body"`
	Note       string    `json:"note,omitempty"   toml:"note,omitempty"`
	Date       time.Time `json:"date"             toml:"date"`
}

type list struct {
	Entries []Entry `toml:"entry"`
}

// IDFor is the stable id of a comment's entry, so setting it again replaces the
// entry rather than adding a second.
func IDFor(r *artifact.Review, commentID string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s/%s/%s#%d/%s", r.Host, r.Owner, r.Repo, r.Number, commentID))

	return hex.EncodeToString(sum[:])[:idLength]
}

// For is the entry a comment of r stands for.
func For(r *artifact.Review, c *artifact.Comment, now time.Time) Entry {
	repo := r.Repo
	if r.Owner != "" {
		repo = r.Owner + "/" + r.Repo
	}

	return Entry{
		ID: IDFor(r, c.ID), Repository: repo, Number: r.Number, Comment: c.ID,
		Path: c.Path, Line: c.Line, Anchor: c.Anchor, Body: c.Body, Note: c.Note, Date: now.UTC(),
	}
}

// Path is the one file the list is kept in.
func Path() (string, error) {
	home, err := artifact.StateHome()
	if err != nil {
		return "", fmt.Errorf("finding the follow-up list: %w", err)
	}

	return filepath.Join(home, "later.toml"), nil
}

// List reads every entry, oldest first.
func List() ([]Entry, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}

	return read(path)
}

func read(path string) ([]Entry, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the list's own file under the user state directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}

	var l list
	if err := toml.Unmarshal(raw, &l); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}

	return l.Entries, nil
}

// Add writes the entry at once. An entry already carrying its id is replaced
// and keeps the date it was first set.
func Add(e Entry) error {
	return edit(func(entries []Entry) ([]Entry, error) {
		if i := slices.IndexFunc(entries, func(x Entry) bool { return x.ID == e.ID }); i >= 0 {
			e.Date = entries[i].Date
			entries[i] = e

			return entries, nil
		}

		return append(entries, e), nil
	})
}

// Remove drops the entry with id. An id the list does not hold is an error, so
// a mistyped one is not read as done.
func Remove(id string) error {
	return edit(func(entries []Entry) ([]Entry, error) {
		i := slices.IndexFunc(entries, func(x Entry) bool { return x.ID == id })
		if i < 0 {
			return nil, fmt.Errorf("%q: %w", id, ErrNoSuchEntry)
		}

		return slices.Delete(entries, i, i+1), nil
	})
}

// Drop removes the entry for id when there is one. Un-setting a comment that
// was never written to the list is not a failure.
func Drop(id string) error {
	if err := Remove(id); err != nil && !errors.Is(err, ErrNoSuchEntry) {
		return err
	}

	return nil
}

func edit(change func([]Entry) ([]Entry, error)) error {
	path, err := Path()
	if err != nil {
		return err
	}

	entries, err := read(path)
	if err != nil {
		return err
	}

	entries, err = change(entries)
	if err != nil {
		return err
	}

	body, err := toml.Marshal(list{Entries: entries})
	if err != nil {
		return fmt.Errorf("encoding the follow-up list: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".later-*.toml")
	if err != nil {
		return fmt.Errorf("writing the follow-up list: %w", err)
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // the rename below already moved it on the happy path

	if _, err := tmp.Write(body); err != nil {
		tmp.Close() //nolint:errcheck,gosec // the write already failed and the file is removed above

		return fmt.Errorf("writing %s: %w", tmp.Name(), err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", tmp.Name(), err)
	}

	if err := os.Chmod(tmp.Name(), fileMode); err != nil {
		return fmt.Errorf("securing %s: %w", tmp.Name(), err)
	}

	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}

	return nil
}
