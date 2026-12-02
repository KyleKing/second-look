package artifact

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// Sizes caches line counts per pull request, in one file because a queue spans
// repositories. A file that cannot be read is no sizes rather than an error.
type Sizes map[string]SizeAt

// SizeAt is stale once the search reports another update time.
type SizeAt struct {
	Updated time.Time
	Size
}

// PRKey names a pull request the way a queue row does.
func PRKey(repository string, number int) string {
	return fmt.Sprintf("%s#%d", repository, number)
}

// SizesPath is where the queue's line counts are kept.
func SizesPath() (string, error) {
	home, err := StateHome()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, "sizes.toml"), nil
}

// The key is a field because a repository name cannot be a bare TOML key.
type sizesFile struct {
	Pulls []sizeRow `toml:"pull"`
}

type sizeRow struct {
	Key     string    `toml:"key"`
	Updated time.Time `toml:"updated"`
	Added   int       `toml:"added"`
	Removed int       `toml:"removed"`
}

// LoadSizes answers every failure with no sizes.
func LoadSizes() Sizes {
	path, err := SizesPath()
	if err != nil {
		return Sizes{}
	}

	body, err := os.ReadFile(path) //nolint:gosec // the state home plus a constant name
	if err != nil {
		return Sizes{}
	}

	var file sizesFile
	if err := toml.NewDecoder(strings.NewReader(string(body))).Decode(&file); err != nil {
		return Sizes{}
	}

	out := make(Sizes, len(file.Pulls))
	for _, r := range file.Pulls {
		out[r.Key] = SizeAt{Updated: r.Updated, Size: Size{Added: r.Added, Removed: r.Removed}}
	}

	return out
}

// SaveSizes replaces the file with what the caller holds.
func SaveSizes(s Sizes) error {
	path, err := SizesPath()
	if err != nil {
		return err
	}

	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	file := sizesFile{Pulls: make([]sizeRow, 0, len(keys))}
	for _, k := range keys {
		file.Pulls = append(file.Pulls, sizeRow{
			Key: k, Updated: s[k].Updated, Added: s[k].Added, Removed: s[k].Removed,
		})
	}

	body, err := toml.Marshal(file)
	if err != nil {
		return fmt.Errorf("encoding the sizes: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}

	if err := os.WriteFile(path, body, filePerm); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}

	return nil
}
