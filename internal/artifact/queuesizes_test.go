package artifact_test

import (
	"os"
	"testing"
	"time"

	"github.com/kyleking/second-look/internal/artifact"
)

// It cannot be parallel: it points HOME at a directory of its own.
func TestSizesRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	if got := artifact.LoadSizes(); len(got) != 0 {
		t.Errorf("a home with no sizes answered %v", got)
	}

	at := time.Date(2026, time.September, 1, 12, 30, 0, 0, time.UTC)
	want := artifact.Sizes{
		"kyleking/second-look#2": {Updated: at, Size: artifact.Size{Added: 38, Removed: 4}},
		"octocat/hello-world#9":  {Updated: at.AddDate(0, 0, -3)},
	}

	if err := artifact.SaveSizes(want); err != nil {
		t.Fatal(err)
	}

	got := artifact.LoadSizes()
	if len(got) != len(want) {
		t.Fatalf("read back %d sizes, want %d", len(got), len(want))
	}

	for key, w := range want {
		if g := got[key]; g.Size != w.Size || !g.Updated.Equal(w.Updated) {
			t.Errorf("%s came back %+v, want %+v", key, g, w)
		}
	}

	path, err := artifact.SizesPath()
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("this is not toml = = ="), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := artifact.LoadSizes(); len(got) != 0 {
		t.Errorf("an unreadable file answered %v", got)
	}
}
