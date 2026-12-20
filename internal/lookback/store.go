package lookback

import (
	"time"

	"github.com/kyleking/aragonite/cache"
)

const (
	// A commit's aftermath never changes once its window is complete, so the
	// memory TTL only bounds how long disk is trusted: aragonite's retention
	// adds a week on top.
	storeTTL = 30 * 24 * time.Hour
	// Bumped when Aftermath gains, loses, or renames a field: an entry written
	// under another version reads as absent.
	storeSchema = 1
)

type record struct {
	Version   int       `json:"version"`
	Aftermath Aftermath `json:"aftermath"`
}

// Store caches complete aftermaths by repository and commit SHA. It writes
// through aragonite's disk cache, which keeps its files owner-only. A nil disk
// keeps entries for the run alone.
type Store struct {
	disk *cache.DiskCache
	mem  *cache.TTLCache[record]
}

// OpenStore returns a store over disk, which may be nil.
func OpenStore(disk *cache.DiskCache) *Store {
	return &Store{disk: disk, mem: cache.NewTTLCache[record](storeTTL)}
}

func (s *Store) slot(repo, sha string) *cache.Snapshot[record] {
	return cache.NewSnapshot(s.mem, s.disk, "lookback-"+repo, sha)
}

// Aftermath is the cached aftermath of a commit.
func (s *Store) Aftermath(repo, sha string) (Aftermath, bool) {
	r, _, ok := s.slot(repo, sha).Load(cache.NoStamp)
	if !ok || r.Version != storeSchema {
		return Aftermath{}, false
	}

	return r.Aftermath, true
}

// SaveAftermath records a. An aftermath whose window is still open is not
// saved, since later commits will change it.
func (s *Store) SaveAftermath(repo, sha string, a Aftermath) {
	if !a.WindowComplete {
		return
	}

	s.slot(repo, sha).Save(cache.NoStamp, record{Version: storeSchema, Aftermath: a})
}
