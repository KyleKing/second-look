package artifact

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// SizePath is keyed by head commit, for the same reason the diff is.
func SizePath(root, sha string) string {
	return filepath.Join(root, Dir, "size", sha+".json")
}

// Size is how many lines a change adds and removes.
type Size struct {
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

// SaveSize records a count so the queue shows it without fetching the diff.
func SaveSize(root, sha string, s Size) error {
	if err := checkSHA(sha); err != nil {
		return err
	}

	body, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("encoding the size: %w", err)
	}

	path := SizePath(root, sha)
	if err := ensureDir(filepath.Dir(path)); err != nil {
		return err
	}

	if err := os.WriteFile(path, body, filePerm); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}

	return nil
}

// LoadSize answers an unreadable file as no count.
func LoadSize(root, sha string) (Size, bool) {
	if err := checkSHA(sha); err != nil {
		return Size{}, false
	}

	body, err := os.ReadFile(SizePath(root, sha))
	if err != nil {
		return Size{}, false
	}

	var out Size
	if err := json.Unmarshal(body, &out); err != nil {
		return Size{}, false
	}

	return out, true
}
