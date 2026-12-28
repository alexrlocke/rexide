package match

import (
	"context"
	"math"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/junegunn/fzf/src/algo"
	"github.com/junegunn/fzf/src/util"
)

// Scheme selects how matches are scored and how ties are broken.
type Scheme int

const (
	// SchemeDefault scores like plain fzf. Shorter items win ties.
	SchemeDefault Scheme = iota
	// SchemePath scores like "fzf --scheme=path". The match nearest the file
	// name wins ties, then the shorter path.
	SchemePath
)

var initOnce sync.Once

// initAlgo sets up fzf's bonus tables once. The tables are package globals in
// fzf, so every matcher shares the "path" scheme for scoring, which also suits
// grep output. The schemes here still differ in how they break ties.
func initAlgo() { initOnce.Do(func() { algo.Init("path") }) }

// chunkSize is the number of items that a worker matches at a time.
const chunkSize = 1024

// minChunk is the smallest number of items worth handing to a worker.
const minChunk = 64

// Items is an append-only list of items to match. It is safe to append while
// searches are running. A search sees the items present when it starts.
type Items struct {
	mu    sync.RWMutex
	chars []util.Chars
	texts []string
}

// Add appends items to the list.
func (it *Items) Add(texts ...string) {
	it.mu.Lock()
	defer it.mu.Unlock()
	for _, t := range texts {
		c := util.ToChars([]byte(t))
		c.Index = int32(len(it.chars))
		it.chars = append(it.chars, c)
		it.texts = append(it.texts, t)
	}
}

// Len returns the number of items.
func (it *Items) Len() int {
	it.mu.RLock()
	defer it.mu.RUnlock()
	return len(it.chars)
}

// Text returns the text of item i.
func (it *Items) Text(i int) string {
	it.mu.RLock()
	defer it.mu.RUnlock()
	return it.texts[i]
}

// snapshot returns the items present now.
func (it *Items) snapshot() []util.Chars {
	it.mu.RLock()
	defer it.mu.RUnlock()
	return it.chars[:len(it.chars):len(it.chars)]
}

// rank orders matches, lowest first. The key packs the sort criteria with the
// most significant first, like Result.points in fzf. The index breaks ties.
type rank struct {
	key   uint64
	index int32
}

func (a rank) less(b rank) bool {
	if a.key != b.key {
		return a.key < b.key
	}
	return a.index < b.index
}

// Result is the outcome of a search.
type Result struct {
	// Total is the number of items searched.
	Total int
	// Partial reports whether the search was unfinished. If so, the result
	// holds only the matches found so far.
	Partial bool
	// mu guards ranks and sorted, because Range and Index reorder them.
	mu sync.Mutex
	// ranks holds the matches. The first sorted of them are in order, best
	// first, and the rest are unordered.
	ranks  []rank
	sorted int
	pat    *Pattern
	scheme Scheme
	chars  []util.Chars
}

// Matched returns the number of items that matched.
func (r *Result) Matched() int { return len(r.ranks) }

// Match is one ranked item.
type Match struct {
	// Index is the position of the item in the Items list.
	Index int
	// Positions holds the offsets of the matched runes, in ascending order.
	Positions []int
}

// Range returns the matches ranked from through to-1, best first, with their
// match positions. It sorts more of the result if needed.
func (r *Result) Range(from, to int) []Match {
	r.mu.Lock()
	defer r.mu.Unlock()
	to = min(to, len(r.ranks))
	if from >= to {
		return nil
	}
	r.sortTo(to)
	slab := util.MakeSlab(slab16Size, slab32Size)
	out := make([]Match, 0, to-from)
	for _, rk := range r.ranks[from:to] {
		m := Match{Index: int(rk.index)}
		if !r.pat.Empty() {
			_, pos := matchItem(r.pat, &r.chars[rk.index], r.scheme != SchemePath, true, true, slab)
			if pos != nil {
				m.Positions = slices.Compact(slices.Sorted(slices.Values(*pos)))
			}
		}
		out = append(out, m)
	}
	return out
}

// Index returns the item ranked at position n, where 0 is the best. It returns
// -1 if there is no such match.
func (r *Result) Index(n int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n < 0 || n >= len(r.ranks) {
		return -1
	}
	r.sortTo(n + 1)
	return int(r.ranks[n].index)
}

// sortTo puts the n best matches first, in order. It uses a partial sort for
// small n, and sorts everything once n exceeds 512.
func (r *Result) sortTo(n int) {
	if n <= r.sorted {
		return
	}
	if r.pat.Empty() {
		// Without a query, the input order is already the final order.
		r.sorted = len(r.ranks)
		return
	}
	cmp := func(a, b rank) int {
		if a.less(b) {
			return -1
		}
		return 1
	}
	if n > 512 || n*8 > len(r.ranks) {
		slices.SortFunc(r.ranks, cmp)
		r.sorted = len(r.ranks)
		return
	}
	want := max(n, min(64, len(r.ranks)))
	// Move the best matches to the front, then sort them.
	selectBest(r.ranks, want)
	slices.SortFunc(r.ranks[:want], cmp)
	r.sorted = want
}

// selectBest reorders a so that its first k elements are its k best, in no
// particular order. It is a quickselect with a median-of-three pivot.
func selectBest(a []rank, k int) {
	lo, hi := 0, len(a)-1
	for lo < hi {
		mid := lo + (hi-lo)/2
		// Move the median of three to a[hi].
		if a[mid].less(a[lo]) {
			a[mid], a[lo] = a[lo], a[mid]
		}
		if a[hi].less(a[lo]) {
			a[hi], a[lo] = a[lo], a[hi]
		}
		if a[mid].less(a[hi]) {
			a[mid], a[hi] = a[hi], a[mid]
		}
		pivot := a[hi]
		p := lo
		for i := lo; i < hi; i++ {
			if a[i].less(pivot) {
				a[i], a[p] = a[p], a[i]
				p++
			}
		}
		a[p], a[hi] = a[hi], a[p]
		switch {
		case p == k || p == k-1:
			return
		case p < k:
			lo = p + 1
		default:
			hi = p - 1
		}
	}
}

// max-heap on rank order: the worst kept match is at h[0]
const (
	slab16Size = 100 * 1024
	slab32Size = 2048
)

// Matcher searches one Items list. It is safe for concurrent use.
//
// A Matcher keeps recent results to make typing fast. Repeating a query, as
// backspacing does, returns the kept result. A query that narrows a kept one
// searches only that result's matches.
type Matcher struct {
	Items  *Items
	Scheme Scheme
	// Budget limits how long Search waits. When it runs out, Search returns a
	// partial result and keeps searching in the background. Repeating the
	// query later returns more matches, or the complete result. Zero means no
	// limit.
	Budget time.Duration
	// FilenameBonus adds FilenameBonusScore to matches that lie entirely in
	// the file name. With it, "main" ranks cmd/x/main.go above main/x/y.go.
	// Without it, the ranking is the same as fzf's.
	FilenameBonus bool
	// Boost returns a value to add to the score of item i, such as its
	// frecency. It may be nil. It must be safe for concurrent use.
	Boost func(i int32) int

	mu sync.Mutex
	// recent holds the latest results, newest last.
	recent []*Result
	// inflight holds the running searches, keyed by query.
	inflight map[string]*search
	pool     sync.Pool
}

// FilenameBonusScore is the score that Matcher.FilenameBonus adds. It is large
// enough for a match inside a word of the file name to beat a match at the
// start of a directory name.
const FilenameBonusScore = 40

// Reset discards the kept results. Call it when the scores returned by Boost
// change.
func (m *Matcher) Reset() {
	m.mu.Lock()
	m.recent = nil
	m.mu.Unlock()
}

// search is a search running in the background.
type search struct {
	pat    *Pattern
	chars  []util.Chars
	cancel context.CancelFunc
	done   chan struct{}
	// res and err are set before done is closed.
	res *Result
	err error

	// mu guards outs, which holds the matches of each finished chunk.
	mu   sync.Mutex
	outs [][]rank
}

// partial returns a result with the matches found so far.
func (s *search) partial(scheme Scheme) *Result {
	s.mu.Lock()
	var ranks []rank
	for _, o := range s.outs {
		ranks = append(ranks, o...)
	}
	s.mu.Unlock()
	return &Result{Total: len(s.chars), Partial: true, ranks: ranks, pat: s.pat, scheme: scheme, chars: s.chars}
}

// keptResults is the number of recent results that a matcher keeps.
const keptResults = 32

// NewMatcher returns a matcher over items.
func NewMatcher(items *Items, scheme Scheme) *Matcher {
	initAlgo()
	m := &Matcher{Items: items, Scheme: scheme}
	m.pool.New = func() any { return util.MakeSlab(slab16Size, slab32Size) }
	return m
}

// Search ranks the items against query. If the search exceeds m.Budget, the
// result is partial. If ctx is cancelled first, Search returns its error.
func (m *Matcher) Search(ctx context.Context, query string) (*Result, error) {
	pat := Parse(query)
	chars := m.Items.snapshot()
	res := &Result{Total: len(chars), pat: pat, scheme: m.Scheme, chars: chars}
	if pat.Empty() {
		res.ranks = make([]rank, len(chars))
		for i := range chars {
			res.ranks[i] = rank{index: int32(i)}
		}
		res.sorted = len(chars)
		return res, nil
	}

	m.mu.Lock()
	// Reuse a finished or running search for the same query and items.
	for _, r := range slices.Backward(m.recent) {
		if r.pat.text == pat.text && r.Total == len(chars) {
			m.mu.Unlock()
			return r, nil
		}
	}
	if s := m.inflight[pat.text]; s != nil && len(s.chars) == len(chars) {
		m.mu.Unlock()
		return m.wait(ctx, s)
	}
	// A running query that this one narrows or widens is one the user has
	// typed past, so stop it. Any others may belong to another picker.
	for text, s := range m.inflight {
		if pat.narrows(s.pat) || s.pat.narrows(pat) {
			s.cancel()
			delete(m.inflight, text)
		}
	}
	// Find the kept result with the fewest matches that this query narrows.
	var base *Result
	for _, r := range slices.Backward(m.recent) {
		if r.Total > len(chars) {
			continue
		}
		if pat.narrows(r.pat) && (base == nil || len(r.ranks) < len(base.ranks)) {
			base = r
		}
	}
	sctx, cancel := context.WithCancel(context.Background())
	s := &search{pat: pat, chars: chars, cancel: cancel, done: make(chan struct{})}
	if m.inflight == nil {
		m.inflight = map[string]*search{}
	}
	m.inflight[pat.text] = s
	m.mu.Unlock()

	go func() {
		defer close(s.done)
		defer cancel()
		var cand []int32
		from := 0
		if base != nil {
			// Search the kept matches, plus any items added since.
			base.mu.Lock()
			cand = make([]int32, 0, len(base.ranks))
			for _, rk := range base.ranks {
				cand = append(cand, rk.index)
			}
			base.mu.Unlock()
			slices.Sort(cand)
			from = base.Total
		}
		ranks, err := m.searchList(sctx, pat, chars, cand, from, s)
		m.mu.Lock()
		if m.inflight[pat.text] == s {
			delete(m.inflight, pat.text)
		}
		if err == nil {
			res.ranks = ranks
			m.recent = append(m.recent, res)
			if len(m.recent) > keptResults {
				m.recent = slices.Delete(m.recent, 0, len(m.recent)-keptResults)
			}
		}
		m.mu.Unlock()
		s.res, s.err = res, err
	}()
	return m.wait(ctx, s)
}

// wait waits for s to finish and returns its result. If the budget runs out
// first, wait returns the matches found so far.
func (m *Matcher) wait(ctx context.Context, s *search) (*Result, error) {
	var timeout <-chan time.Time
	if m.Budget > 0 {
		t := time.NewTimer(m.Budget)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case <-s.done:
		if s.err != nil {
			// A newer query stopped this search, so its matches are all there
			// are.
			return s.partial(m.Scheme), nil
		}
		return s.res, nil
	case <-timeout:
		return s.partial(m.Scheme), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// searchList matches the items at the sorted indexes in cand, and then every
// item from index from onward. If cand is nil, it matches every item. If s is
// not nil, searchList adds the matches of each chunk to s as it finishes.
func (m *Matcher) searchList(ctx context.Context, pat *Pattern, chars []util.Chars, cand []int32, from int, s *search) ([]rank, error) {
	type job struct {
		list []int32 // or a range when nil
		lo   int
		hi   int
	}
	var jobs []job
	if cand != nil {
		// A narrowed list is short, so use smaller chunks to keep every core
		// busy.
		size := max(minChunk, min(chunkSize, (len(cand)+4*runtime.NumCPU()-1)/(4*runtime.NumCPU())))
		for lo := 0; lo < len(cand); lo += size {
			jobs = append(jobs, job{list: cand[lo:min(lo+size, len(cand))]})
		}
	} else {
		from = 0
	}
	for lo := from; lo < len(chars); lo += chunkSize {
		jobs = append(jobs, job{lo: lo, hi: min(lo+chunkSize, len(chars))})
	}
	if len(jobs) == 0 {
		return nil, nil
	}

	// Leave a core free during a full scan, because it may continue in the
	// background while the server answers requests. A narrowed search is short
	// and the user is waiting for it, so it uses every core.
	procs := runtime.GOMAXPROCS(0)
	if cand == nil {
		procs--
	}
	workers := max(1, min(procs, len(jobs)))
	outs := make([][]rank, len(jobs))
	if s != nil {
		s.mu.Lock()
		s.outs = make([][]rank, len(jobs))
		s.mu.Unlock()
	}
	var next int64 = -1
	var mu sync.Mutex
	take := func() int {
		mu.Lock()
		defer mu.Unlock()
		next++
		return int(next)
	}
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			slab := m.pool.Get().(*util.Slab)
			defer m.pool.Put(slab)
			for {
				j := take()
				if j >= len(jobs) || ctx.Err() != nil {
					return
				}
				jb := jobs[j]
				var out []rank
				one := func(i int32) {
					c := &chars[i]
					if ms, _ := matchItem(pat, c, m.Scheme != SchemePath, m.Scheme == SchemePath, false, slab); ms.ok {
						out = append(out, rank{key: m.key(pat, c, ms), index: i})
					}
				}
				if jb.list != nil {
					for _, i := range jb.list {
						one(i)
					}
				} else {
					for i := jb.lo; i < jb.hi; i++ {
						one(int32(i))
					}
				}
				outs[j] = out
				if s != nil {
					s.mu.Lock()
					s.outs[j] = out
					s.mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	n := 0
	for _, o := range outs {
		n += len(o)
	}
	ranks := make([]rank, 0, n)
	for _, o := range outs {
		ranks = append(ranks, o...)
	}
	return ranks, nil
}

// matchScore is the outcome of matching one item: its score, and the bounds
// that are needed to break ties.
type matchScore struct {
	ok               bool
	score            int
	minBegin, maxEnd int
	valid            bool
}

// matchItem matches c against p. If withPos is true, fzf computes exact
// bounds. If collect is true, matchItem also returns the matched positions.
//
// SchemePath needs exact bounds to compare distances from the file name.
// Without them, fzf's FuzzyMatchV2 may report an inexact start.
func matchItem(p *Pattern, c *util.Chars, forward, withPos, collect bool, slab *util.Slab) (matchScore, *[]int) {
	var all *[]int
	if collect {
		all = &[]int{}
	}
	ms := matchScore{ok: true, minBegin: math.MaxInt32}
	for _, set := range p.sets {
		matched := false
		var off [2]int
		var score int
		for _, t := range set {
			res, pos := algos[t.typ](t.caseSensitive, t.normalize, forward, c, t.text, withPos, slab)
			if res.Start >= 0 {
				if t.inv {
					continue
				}
				off, score, matched = [2]int{res.Start, res.End}, res.Score, true
				if collect {
					if pos != nil {
						*all = append(*all, *pos...)
					} else {
						for i := res.Start; i < res.End; i++ {
							*all = append(*all, i)
						}
					}
				}
				break
			} else if t.inv {
				off, score, matched = [2]int{0, 0}, 0, true
				continue
			}
		}
		if !matched {
			return matchScore{}, nil
		}
		ms.score += score
		if off[0] < off[1] {
			ms.minBegin = min(ms.minBegin, off[0])
			ms.maxEnd = max(ms.maxEnd, off[1])
			ms.valid = true
		}
	}
	return ms, all
}

// key packs the sort criteria into one comparable number, like
// buildResultFromBounds in fzf. The score comes first, then for SchemePath the
// distance from the last separator to the match, then the length.
func (m *Matcher) key(p *Pattern, c *util.Chars, ms matchScore) uint64 {
	last := -1
	if m.Scheme == SchemePath || m.FilenameBonus {
		for i := c.Length() - 1; i >= 0; i-- {
			if r := c.Get(i); r == '/' || r == '\\' {
				last = i
				break
			}
		}
	}
	s := ms.score
	if m.FilenameBonus && ms.valid && ms.minBegin > last {
		s += FilenameBonusScore
	}
	if m.Boost != nil {
		s += m.Boost(c.Index)
	}
	score := uint64(math.MaxUint16 - asUint16(s))
	length := uint64(c.TrimLength())
	if m.Scheme != SchemePath {
		return score<<48 | length<<32
	}
	pathname := uint64(math.MaxUint16)
	if ms.valid && last <= ms.minBegin {
		pathname = uint64(asUint16(ms.minBegin - last))
	}
	return score<<48 | pathname<<32 | length<<16
}

// asUint16 converts v to a uint16, clamping it to the valid range.
func asUint16(v int) uint16 {
	if v < 0 {
		return 0
	}
	if v > math.MaxUint16 {
		return math.MaxUint16
	}
	return uint16(v)
}
