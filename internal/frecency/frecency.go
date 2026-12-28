// Package frecency remembers which files were picked, and scores them by how
// often and how recently that happened.
//
// The scoring follows zoxide. Each visit adds to a file's score, and the total
// is weighted by the age of the last visit. The scores raise familiar files in
// the matcher's ranking, and the store also backs the recent source.
package frecency

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Entry records the visits to one file.
type Entry struct {
	// Visits is the number of visits. Pruning may scale it down.
	Visits float64 `json:"visits"`
	// Last is the time of the last visit, in Unix seconds.
	Last int64 `json:"last"`
}

// Store keeps entries in a JSON file. It is safe for concurrent use.
type Store struct {
	// Path is the JSON file. If empty, entries are kept in memory only.
	Path string
	// Now returns the current time. If nil, time.Now is used.
	Now func() time.Time
	// Max is the number of entries to keep. Zero means 2,000.
	Max int

	mu      sync.RWMutex
	entries map[string]Entry
	// version counts changes, so that callers can cache derived values.
	version int
	loaded  bool
}

// Open returns the store at path. It loads the file if it exists.
func Open(path string) *Store {
	s := &Store{Path: path}
	s.load()
	return s
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) load() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded = true
	s.entries = map[string]Entry{}
	if s.Path == "" {
		return
	}
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return
	}
	json.Unmarshal(b, &s.entries)
	if s.entries == nil {
		s.entries = map[string]Entry{}
	}
}

// Add records a visit to each absolute path and saves the store.
func (s *Store) Add(paths ...string) error {
	s.mu.Lock()
	now := s.now().Unix()
	for _, p := range paths {
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		e := s.entries[p]
		e.Visits++
		e.Last = now
		s.entries[p] = e
	}
	s.prune()
	s.version++
	data, err := json.Marshal(s.entries)
	s.mu.Unlock()
	if err != nil || s.Path == "" {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// prune drops the entries with the lowest scores until at most Max remain. The
// caller must hold s.mu.
func (s *Store) prune() {
	limit := s.Max
	if limit == 0 {
		limit = 2000
	}
	if len(s.entries) <= limit {
		return
	}
	now := s.now().Unix()
	type kv struct {
		p string
		f float64
	}
	all := make([]kv, 0, len(s.entries))
	for p, e := range s.entries {
		all = append(all, kv{p, score(e, now)})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].f > all[j].f })
	for _, x := range all[limit:] {
		delete(s.entries, x.p)
	}
}

// score returns the frecency of e: its visits, weighted by the age of the
// last.
func score(e Entry, now int64) float64 {
	age := now - e.Last
	switch {
	case age < 3600:
		return e.Visits * 4
	case age < 86400:
		return e.Visits * 2
	case age < 7*86400:
		return e.Visits * 0.5
	}
	return e.Visits * 0.25
}

// Score returns the frecency of the file at abs, or 0 if it was never visited.
func (s *Store) Score(abs string) float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[abs]
	if !ok {
		return 0
	}
	return score(e, s.now().Unix())
}

// Version returns a number that changes whenever the store does.
func (s *Store) Version() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.version
}

// Boosts returns the matcher boost of each remembered file under root, keyed
// by its path relative to root. Boosts grow logarithmically. A file that is
// visited every day ranks above a slightly better match, but not above a much
// better one.
func (s *Store) Boosts(root string) map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now().Unix()
	prefix := strings.TrimSuffix(root, "/") + "/"
	out := map[string]int{}
	for p, e := range s.entries {
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		out[p[len(prefix):]] = Boost(score(e, now))
	}
	return out
}

// Boost converts a frecency score into a matcher score bonus.
func Boost(f float64) int {
	if f <= 0 {
		return 0
	}
	return int(math.Round(16 * math.Log2(1+f)))
}

// Recent returns up to limit remembered files that still exist, most recent
// first.
func (s *Store) Recent(limit int) []string {
	s.mu.RLock()
	type kv struct {
		p    string
		last int64
	}
	all := make([]kv, 0, len(s.entries))
	for p, e := range s.entries {
		all = append(all, kv{p, e.Last})
	}
	s.mu.RUnlock()
	sort.Slice(all, func(i, j int) bool {
		if all[i].last != all[j].last {
			return all[i].last > all[j].last
		}
		return all[i].p < all[j].p
	})
	var out []string
	for _, x := range all {
		if len(out) >= limit {
			break
		}
		if fi, err := os.Stat(x.p); err == nil && !fi.IsDir() {
			out = append(out, x.p)
		}
	}
	return out
}
