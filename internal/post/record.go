package post

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/history"
)

// The staged file is deleted once a review posts, which is the right call for
// posting and the wrong one for auditing: nothing on disk then said what was
// sent, when, or what GitHub called it. The record is the audit half — the
// review as it went out plus the id it landed as — under posted/, where a
// staged-review listing never looks, and again in the user state directory,
// where a pass across repositories reads it.

// The record's modes: the directory a person may list and the file only they
// may read, matching the staged file's own modes.
const (
	postedDirMode  = 0o750
	postedFileMode = 0o600
)

// writeRecord keeps the receipt for a post that reached GitHub. It runs before
// the staged file is removed, so a failure is reported while the artifact
// still says everything the record would have. Comment names the one staged
// comment a record stands for, and is empty where it is the whole review.
func writeRecord(root string, r *artifact.Review, id int64, nodeID, kind, comment string) error {
	rec := history.Record{
		Posted: history.Meta{ID: id, NodeID: nodeID, Kind: kind, Comment: comment, At: time.Now().UTC()},
		Review: r,
	}

	body, err := history.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encoding the record: %w", err)
	}

	dir := filepath.Join(root, artifact.Dir, "posted")

	if err := os.MkdirAll(dir, postedDirMode); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}

	path := filepath.Join(dir, fmt.Sprintf("pr-%d-%d.toml", r.Number, id))
	if err := os.WriteFile(path, body, postedFileMode); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}

	if err := history.Save(rec); err != nil {
		return fmt.Errorf("copying the record to the history: %w", err)
	}

	return nil
}
