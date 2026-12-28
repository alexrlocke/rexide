package match

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestTypingLatency measures how long each key press takes when typing queries
// over the list in $REXIDE_BENCH_LIST, which has one path per line. It is
// skipped if the variable is not set.
func TestTypingLatency(t *testing.T) {
	list := os.Getenv("REXIDE_BENCH_LIST")
	if list == "" {
		t.Skip("set REXIDE_BENCH_LIST to a file list")
	}
	b, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	paths := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	queries := []string{"nixosmodsshd", "default.nix", "pkgs/by-name", "sshd", "kde plasma", "servi netw", "cargo lock", "xyzzy", "mod", "python3 setup"}
	var times []time.Duration
	for _, q := range queries {
		items := &Items{}
		items.Add(paths...)
		m := NewMatcher(items, SchemePath)
		for i := 1; i <= len(q); i++ {
			t0 := time.Now()
			res, err := m.Search(context.Background(), q[:i])
			if err != nil {
				t.Fatal(err)
			}
			res.Range(0, 40)
			times = append(times, time.Since(t0))
			if os.Getenv("V") != "" {
				t.Logf("%-14q %6d %v", q[:i], res.Matched(), time.Since(t0))
			}
		}
		// Backspacing cannot narrow the results.
		for i := len(q) - 1; i >= 1; i-- {
			t0 := time.Now()
			res, _ := m.Search(context.Background(), q[:i])
			res.Range(0, 40)
			times = append(times, time.Since(t0))
		}
	}
	slices.Sort(times)
	pct := func(p float64) time.Duration { return times[int(float64(len(times)-1)*p)] }
	t.Logf("%d items, %d keys: p50 %v  p95 %v  p99 %v  max %v", len(paths), len(times), pct(0.5), pct(0.95), pct(0.99), times[len(times)-1])
}
