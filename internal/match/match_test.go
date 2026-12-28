package match

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/junegunn/fzf/src/algo"
	"github.com/junegunn/fzf/src/util"
)

// TestMain lets TestAlgoCanary run each scheme in a child process. fzf's
// algo.Init changes package globals that a later Init does not fully reset.
func TestMain(m *testing.M) {
	if s := os.Getenv("REXIDE_CANARY_SCHEME"); s != "" {
		algo.Init(s)
	}
	os.Exit(m.Run())
}

// updateFzf regenerates the golden rankings by running the fzf binary in $FZF.
// Build it from the pinned module with "go build github.com/junegunn/fzf".
var updateFzf = flag.Bool("update-fzf", false, "regenerate ranking goldens from $FZF --filter")

func readLines(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("test-fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

const topN = 15

// TestRankingMatchesFzf checks that the top results of each query, in order,
// are the same as those of "fzf --filter --scheme=path" over the same list.
func TestRankingMatchesFzf(t *testing.T) {
	paths := readLines(t, "paths.txt")
	queries := readLines(t, "queries.txt")
	golden := filepath.Join("test-fixtures", "ranking.golden")
	if *updateFzf {
		bin := os.Getenv("FZF")
		if bin == "" {
			t.Fatal("set FZF to an fzf binary built from the pinned module")
		}
		var b strings.Builder
		for _, q := range queries {
			cmd := exec.Command(bin, "--filter", q, "--scheme=path")
			cmd.Stdin = strings.NewReader(strings.Join(paths, "\n") + "\n")
			out, _ := cmd.Output() // exit 1 means no match
			lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
			if len(lines) == 1 && lines[0] == "" {
				lines = nil
			}
			fmt.Fprintf(&b, "query %q %d\n", q, len(lines))
			for _, l := range lines[:min(topN, len(lines))] {
				fmt.Fprintf(&b, "  %s\n", l)
			}
		}
		if err := os.WriteFile(golden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	wantBlocks := strings.Split(string(want), "query ")[1:]

	items := &Items{}
	items.Add(paths...)
	m := NewMatcher(items, SchemePath)
	for i, q := range queries {
		t.Run(q, func(t *testing.T) {
			res, err := m.Search(context.Background(), q)
			if err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			fmt.Fprintf(&b, "%q %d\n", q, res.Matched())
			for _, mt := range res.Range(0, topN) {
				fmt.Fprintf(&b, "  %s\n", items.Text(mt.Index))
			}
			if got := b.String(); got != wantBlocks[i] {
				t.Errorf("ranking differs from fzf\n--- fzf\n%s--- ours\n%s", wantBlocks[i], got)
			}
		})
	}
}

// TestNarrowingKeepsResults types a query one key at a time, so that each
// search starts from the matches of the last one. The ranking must be the same
// as that of a fresh search.
func TestNarrowingKeepsResults(t *testing.T) {
	paths := readLines(t, "paths.txt")
	cases := []struct{ name, query string }{
		{name: "one term", query: "nixosmodsshd"},
		{name: "two terms", query: "ssh nix"},
		{name: "smart case", query: "pkgsMod"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := &Items{}
			items.Add(paths...)
			typed := NewMatcher(items, SchemePath)
			var res *Result
			for i := 1; i <= len(tc.query); i++ {
				var err error
				if res, err = typed.Search(context.Background(), tc.query[:i]); err != nil {
					t.Fatal(err)
				}
			}
			fresh, _ := NewMatcher(items, SchemePath).Search(context.Background(), tc.query)
			if res.Matched() != fresh.Matched() {
				t.Fatalf("matched %d, fresh search %d", res.Matched(), fresh.Matched())
			}
			for i := range min(50, fresh.Matched()) {
				if res.Index(i) != fresh.Index(i) {
					t.Fatalf("rank %d: %s, fresh search %s", i, items.Text(res.Index(i)), items.Text(fresh.Index(i)))
				}
			}
		})
	}
}

func TestPositions(t *testing.T) {
	cases := []struct {
		name, item, query string
		want              []int
	}{
		{name: "fuzzy", item: "src/main.go", query: "smg", want: []int{0, 4, 9}},
		{name: "exact", item: "src/main.go", query: "'main", want: []int{4, 5, 6, 7}},
		{name: "inverse adds none", item: "src/main.go", query: "go !test", want: []int{9, 10}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := &Items{}
			items.Add(tc.item)
			res, _ := NewMatcher(items, SchemePath).Search(context.Background(), tc.query)
			got := res.Range(0, 1)
			if len(got) != 1 || fmt.Sprint(got[0].Positions) != fmt.Sprint(tc.want) {
				t.Fatalf("got %v, want positions %v", got, tc.want)
			}
		})
	}
}

// TestAlgoCanary compares scores from fzf's algo package with recorded ones. A
// difference means that the pinned version of fzf has changed its scoring.
func TestAlgoCanary(t *testing.T) {
	items := readLines(t, "fzf_items.txt")
	patterns := readLines(t, "fzf_patterns.txt")
	f, err := os.Open(filepath.Join("test-fixtures", "fzf_scores.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fns := map[string]algo.Algo{"v1": algo.FuzzyMatchV1, "v2": algo.FuzzyMatchV2, "exact": algo.ExactMatchNaive,
		"boundary": algo.ExactMatchBoundary, "prefix": algo.PrefixMatch, "suffix": algo.SuffixMatch, "equal": algo.EqualMatch}
	slab := util.MakeSlab(slab16Size, slab32Size)
	scheme := os.Getenv("REXIDE_CANARY_SCHEME")
	if scheme == "" {
		for _, s := range []string{"default", "path", "history"} {
			t.Run(s, func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestAlgoCanary$")
				cmd.Env = append(os.Environ(), "REXIDE_CANARY_SCHEME="+s)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
			})
		}
		return
	}
	{
		{
			sc := bufio.NewScanner(f)
			bad := 0
			for sc.Scan() {
				fl := strings.Fields(sc.Text())
				if fl[0] != scheme {
					continue
				}
				cs, fwd := fl[2] == "1", fl[3] == "1"
				ii, _ := strconv.Atoi(fl[4])
				pi, _ := strconv.Atoi(fl[5])
				pat := patterns[pi]
				if !cs {
					pat = strings.ToLower(pat)
				}
				chars := util.ToChars([]byte(items[ii]))
				res, pos := fns[fl[1]](cs, false, fwd, &chars, []rune(pat), true, slab)
				got := fmt.Sprintf("%d %d %d", res.Start, res.End, res.Score)
				if want := strings.Join(fl[6:9], " "); got != want {
					if bad++; bad <= 10 {
						t.Errorf("%s: got %s", sc.Text(), got)
					}
				}
				_ = pos
			}
		}
	}
}

func TestBudget(t *testing.T) {
	ctx := context.Background()
	items := &Items{}
	for i := range 50000 {
		items.Add(fmt.Sprintf("pkgs/by-name/p%d/package%d/default.nix", i%997, i))
	}
	want := func(q string) []Match {
		m := NewMatcher(items, SchemePath)
		res, err := m.Search(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return res.Range(0, 20)
	}
	cases := []struct {
		name    string
		queries []string
	}{
		{name: "one query", queries: []string{"pkgdef"}},
		{name: "typing past a running search", queries: []string{"p", "pk", "pkg", "pkgd"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := NewMatcher(items, SchemePath)
			m.Budget = time.Nanosecond
			sawPartial := false
			for _, q := range tc.queries {
				if _, err := m.Search(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			last := tc.queries[len(tc.queries)-1]
			var res *Result
			deadline := time.Now().Add(10 * time.Second)
			for {
				var err error
				if res, err = m.Search(ctx, last); err != nil {
					t.Fatal(err)
				}
				if !res.Partial {
					break
				}
				sawPartial = true
				if time.Now().After(deadline) {
					t.Fatal("the search never finished")
				}
				time.Sleep(time.Millisecond)
			}
			if !sawPartial {
				t.Log("the search finished within the budget: nothing partial seen")
			}
			if got, w := res.Range(0, 20), want(last); fmt.Sprint(got) != fmt.Sprint(w) {
				t.Fatalf("with a budget the result differs:\n got %v\nwant %v", got, w)
			}
		})
	}
}

func TestSelectBest(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	cases := []struct {
		name string
		n, k int
		// keys is the number of distinct keys. A small number tests ties.
		keys int
	}{
		{name: "k of many", n: 5000, k: 64, keys: 1 << 30},
		{name: "many ties", n: 5000, k: 100, keys: 3},
		{name: "k is all", n: 10, k: 10, keys: 5},
		{name: "k is one", n: 1000, k: 1, keys: 1 << 30},
		{name: "two", n: 2, k: 1, keys: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := make([]rank, tc.n)
			for i := range a {
				a[i] = rank{key: uint64(rng.IntN(tc.keys)), index: int32(i)}
			}
			want := slices.Clone(a)
			slices.SortFunc(want, func(x, y rank) int {
				if x.less(y) {
					return -1
				}
				return 1
			})
			selectBest(a, tc.k)
			got := slices.Clone(a[:tc.k])
			slices.SortFunc(got, func(x, y rank) int {
				if x.less(y) {
					return -1
				}
				return 1
			})
			if !slices.Equal(got, want[:tc.k]) {
				t.Fatalf("the best %d differ:\n got %v\nwant %v", tc.k, got[:min(5, len(got))], want[:min(5, tc.k)])
			}
		})
	}
}
