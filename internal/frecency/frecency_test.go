package frecency

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestStore(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "sub", "b.go")
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(a, nil, 0o644)
	os.WriteFile(b, nil, 0o644)
	now := time.Unix(1_000_000, 0)
	path := filepath.Join(dir, "state", "frecency.json")
	s := &Store{Path: path, Now: func() time.Time { return now }}
	s.load()

	s.Add(a)
	now = now.Add(2 * time.Hour)
	s.Add(b, b)

	cases := []struct {
		name string
		got  any
		want any
	}{
		{name: "a visit over an hour ago counts double", got: s.Score(a), want: 2.0},
		{name: "two visits just now count four times each", got: s.Score(b), want: 8.0},
		{name: "never visited", got: s.Score(filepath.Join(dir, "x")), want: 0.0},
		{name: "boosts are by path under the root", got: s.Boosts(dir), want: map[string]int{"a.go": Boost(2), "sub/b.go": Boost(8)}},
		{name: "recent is newest first", got: s.Recent(10), want: []string{b, a}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !equal(tc.got, tc.want) {
				t.Fatalf("got %v, want %v", tc.got, tc.want)
			}
		})
	}

	t.Run("saved and read back", func(t *testing.T) {
		again := &Store{Path: path, Now: func() time.Time { return now }}
		again.load()
		if got := again.Score(b); got != 8 {
			t.Fatalf("score after reload = %v, want 8", got)
		}
	})
	t.Run("a deleted file leaves recent", func(t *testing.T) {
		os.Remove(a)
		if got := s.Recent(10); !slices.Equal(got, []string{b}) {
			t.Fatalf("recent = %v, want [%s]", got, b)
		}
	})
}

func equal(a, b any) bool {
	switch x := a.(type) {
	case []string:
		return slices.Equal(x, b.([]string))
	case map[string]int:
		y := b.(map[string]int)
		if len(x) != len(y) {
			return false
		}
		for k, v := range x {
			if y[k] != v {
				return false
			}
		}
		return true
	}
	return a == b
}
