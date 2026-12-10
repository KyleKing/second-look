package artifact

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"
)

// Dir is the artifact directory, relative to the repository root.
const Dir = ".second-look"

const (
	dirPerm  = 0o750
	filePerm = 0o600
)

// ensureDir creates dir and keeps the artifact tree out of the repository's
// own status. Without the ignore file the working copy is never clean, so a
// checkout guard reading the uncommitted count refuses to move for state
// second-look wrote itself.
func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}

	tree, ok := treeRoot(dir)
	if !ok {
		return nil
	}

	ignore := filepath.Join(tree, ".gitignore")
	if _, err := os.Stat(ignore); err == nil {
		return nil
	}

	if err := os.WriteFile(ignore, []byte("*\n"), filePerm); err != nil {
		return fmt.Errorf("writing %s: %w", ignore, err)
	}

	return nil
}

// treeRoot walks up from a directory inside the artifact tree to the tree
// itself, so a nested directory ignores through the same file rather than its
// own. It reports false for a directory outside any artifact tree, where
// there is nothing of second-look's to hide.
func treeRoot(dir string) (string, bool) {
	for filepath.Base(dir) != Dir {
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}

		dir = parent
	}

	return dir, true
}

// Path is where the review for a pull request is kept.
func Path(root string, number int) string {
	return filepath.Join(root, Dir, fmt.Sprintf("pr-%d.toml", number))
}

// LocalFile names the review of the checkout's own change. Unlike a pull
// request's artifact it is never adopted into the store, because the notes in
// it belong to the working copy they describe.
const LocalFile = "local.toml"

// LocalPath is where a local review is kept: beside the working copy it is
// about, rather than in the store the pull request artifacts move to.
func LocalPath(root string) string {
	return filepath.Join(root, Dir, LocalFile)
}

// SeenDir is where read marks are kept, one file per review in the shape
// aragonite/seen reads and writes.
func SeenDir(root string) string {
	return filepath.Join(root, Dir, "seen")
}

// SeenPath is where a pull request's read hunks are kept. It is keyed by pull
// request rather than by head commit, because surviving a new head is the one
// thing that file exists to do.
func SeenPath(root string, number int) string {
	return filepath.Join(SeenDir(root), fmt.Sprintf("pr-%d.toml", number))
}

// LocalSeenPath is where a local review's read hunks are kept. One file serves
// both diff sources: hunk ids key on content, so a hunk already read in the
// other mode is already read here.
func LocalSeenPath(root string) string {
	return filepath.Join(SeenDir(root), "local.toml")
}

// TodoPath is where the set of comments waiting on an agent is written, so the
// agent reads a file rather than being handed a screenful through a pipe.
func TodoPath(root string, number int) string {
	return filepath.Join(root, Dir, "todo", fmt.Sprintf("pr-%d.md", number))
}

// Load reads and validates a review. An unknown key is an error rather than a
// silent drop: a hand-edit that misspells a field should say so, and a field the
// schema does not know is a field the posting allowlist cannot classify.
func Load(path string) (*Review, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the path is built from the repo root and a PR number
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}

	var r Review
	dec := toml.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&r); err != nil {
		if strict, ok := errors.AsType[*toml.StrictMissingError](err); ok {
			return nil, fmt.Errorf("%s: %w\n%s", path, ErrUnknownKey, strict.String())
		}

		return nil, fmt.Errorf("%s: %w", path, err)
	}

	r.DropLegacySeverity()

	if err := r.Validate(); err != nil {
		return nil, fmt.Errorf("%s:\n%w", path, err)
	}

	return &r, nil
}

var warnSeverity sync.Once

// DropLegacySeverity clears the removed severity key from every comment and warns once per process.
func (r *Review) DropLegacySeverity() {
	for i := range r.Comments {
		if r.Comments[i].LegacySeverity == "" {
			continue
		}

		r.Comments[i].LegacySeverity = ""

		warnSeverity.Do(func() {
			fmt.Fprintln(os.Stderr, "second-look: severity is no longer kept and was dropped; write Nit: in the body")
		})
	}
}

// LoadOrNew reads a review, or returns an empty one when the file is not there
// yet. Any other failure is returned: a review that exists but will not parse
// is a hand-edit to repair, and replacing it drops every staged comment.
func LoadOrNew(path string) (*Review, error) {
	r, err := Load(path)

	switch {
	case err == nil:
		return r, nil
	case errors.Is(err, fs.ErrNotExist):
		return &Review{Version: SchemaVersion}, nil
	default:
		return nil, err
	}
}

// Save writes the review, replacing the file atomically so an interrupted write
// cannot leave a half-parsed review behind.
func Save(path string, r *Review) error {
	if err := r.Validate(); err != nil {
		return fmt.Errorf("refusing to write %s: %w", path, err)
	}

	if err := ensureDir(filepath.Dir(path)); err != nil {
		return err
	}

	data, err := toml.Marshal(r)
	if err != nil {
		return fmt.Errorf("encoding the review: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".pr-*.toml")
	if err != nil {
		return fmt.Errorf("creating a temporary file beside %s: %w", path, err)
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // the rename below already moved it on the happy path

	if _, err := tmp.Write(data); err != nil {
		tmp.Close() //nolint:errcheck,gosec // the write already failed and the file is removed below

		return fmt.Errorf("writing %s: %w", tmp.Name(), err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", tmp.Name(), err)
	}

	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}

	return nil
}

// Upsert adds a comment, or replaces the one already carrying its id.
func (r *Review) Upsert(c Comment) {
	for i := range r.Comments {
		if c.ID != "" && r.Comments[i].ID == c.ID {
			r.Comments[i] = c

			return
		}
	}

	r.Comments = append(r.Comments, c)
}

// Drafts returns the comments still marked draft. Posting refuses while any
// remain, so an unfinished thought is never published and never quietly dropped.
func (r *Review) Drafts() []Comment { return r.withStatus(StatusDraft) }

// Todos returns the comments an agent still owes work on, replies included.
func (r *Review) Todos() []Comment { return r.withStatus(StatusTodo) }

// TodoReplies returns the todo comments that answer a thread. They post like
// any reply: the work they name is handed off after the post.
func (r *Review) TodoReplies() []Comment { return r.todosWhere(true) }

// TodoReply is a todo comment answering a thread.
func (c *Comment) TodoReply() bool { return c.Status == StatusTodo && c.InReplyTo != 0 }

// todosWhere splits todos into replies and the review's own comments, of which
// only the latter hold a post back.
func (r *Review) todosWhere(replies bool) []Comment {
	all := r.withStatus(StatusTodo)

	var out []Comment

	for i := range all {
		if (all[i].InReplyTo != 0) == replies {
			out = append(out, all[i])
		}
	}

	return out
}

func (r *Review) withStatus(status string) []Comment {
	var out []Comment

	for i := range r.Comments {
		if r.Comments[i].Status == status {
			out = append(out, r.Comments[i])
		}
	}

	return out
}
