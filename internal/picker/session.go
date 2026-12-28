package picker

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alexrlocke/rexide/internal/index"
	"github.com/alexrlocke/rexide/internal/match"
)

// Deps holds the dependencies that sessions share.
type Deps struct {
	Index *index.Manager
	Tools Tools
}

// Session is one open picker. It holds the picker's list, query, toggles and
// selection, and is safe for concurrent use.
type Session struct {
	ID   string
	Spec Spec
	deps Deps

	mu     sync.Mutex
	flags  index.Flags
	regex  bool
	live   bool
	search string
	lst    list
	query  string
	res    *match.Result
	// selected maps the key of each selected item to its index in selOrder,
	// which holds the items in the order they were selected.
	selected map[string]int
	selOrder []Item
	used     time.Time
}

// State holds the toggles and the selection count, which the picker shows in
// its title.
type State struct {
	Hidden  bool   `json:"hidden"`
	Ignored bool   `json:"ignored"`
	Follow  bool   `json:"follow"`
	Regex   bool   `json:"regex"`
	Live    bool   `json:"live"`
	CanLive bool   `json:"can_live"`
	Search  string `json:"search,omitempty"`
	// Selected is the number of selected items.
	Selected int `json:"selected"`
}

// NewSession opens a session for spec. It returns an error if the source is
// unknown.
func NewSession(id string, spec Spec, deps Deps) (*Session, error) {
	s := &Session{
		ID: id, Spec: spec, deps: deps,
		flags:    index.Flags{Hidden: spec.Hidden, Ignored: spec.Ignored, Follow: spec.Follow},
		regex:    boolOr(spec.Regex, true),
		selected: map[string]int{},
		used:     time.Now(),
	}
	switch spec.Source {
	case "grep":
		s.live = boolOr(spec.Live, spec.Search == "")
		s.search = spec.Search
	case "files", "git_status", "cmd", "jsonl", "items":
	default:
		return nil, fmt.Errorf("unknown source %q", spec.Source)
	}
	s.relist()
	return s, nil
}

// relist builds the list again after a toggle or a new grep pattern. The
// caller must hold s.mu, except in NewSession.
func (s *Session) relist() {
	if old, ok := s.lst.(*itemList); ok {
		old.stop()
	}
	s.res = nil
	sp := s.Spec
	switch sp.Source {
	case "files":
		s.lst = fileList{s.deps.Index.Get(sp.Root, s.flags)}
	case "grep":
		if s.search == "" {
			s.lst = staticList(nil, match.SchemeDefault)
			return
		}
		s.lst = grepList(s.deps.Tools, sp.Root, s.search, sp.Args, s.regex, s.flags)
	case "git_status":
		s.lst = gitStatusList(s.deps.Tools, sp.Root)
	case "cmd":
		s.lst = cmdList(sp.Cmd, sp.Root, sp.As)
	case "jsonl":
		s.lst = cmdList(sp.Cmd, sp.Root, "jsonl")
	case "items":
		items := make([]Item, len(sp.Items))
		for i, it := range sp.Items {
			items[i] = normalize(it)
		}
		scheme := match.SchemeDefault
		if len(items) > 0 && items[0].Kind == KindFile {
			scheme = match.SchemePath
		}
		s.lst = staticList(items, scheme)
	}
}

// Close stops any command that the session is running.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.lst.(*itemList); ok {
		l.stop()
	}
}

// LastUsed returns the time of the session's last query.
func (s *Session) LastUsed() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.used
}

// Page is the answer to a query. It holds the counts and the requested rows.
type Page struct {
	Matched int  `json:"matched"`
	Total   int  `json:"total"`
	Loading bool `json:"loading"`
	// Partial reports whether the ranking is unfinished. If so, repeat the
	// query to get more.
	Partial bool   `json:"partial"`
	Offset  int    `json:"offset"`
	Rows    []Row  `json:"rows"`
	Note    string `json:"note,omitempty"`
	State   State  `json:"state"`
	Micros  int64  `json:"us"`
}

// Query ranks the list against q and renders up to limit rows from offset,
// each at most width cells wide. In live grep, q is the pattern to search for.
func (s *Session) Query(ctx context.Context, q string, offset, limit, width int) (*Page, error) {
	t0 := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.used = t0
	if s.live && q != s.search {
		s.search = q
		s.relist()
	}
	filter := q
	if s.live {
		filter = ""
	}
	if !boolOr(s.Spec.Matcher.Smartcase, true) {
		filter = strings.ToLower(filter)
	}
	s.query = q
	m := s.lst.Matcher()
	res, err := m.Search(ctx, filter)
	if err != nil {
		return nil, err
	}
	s.res = res
	p := &Page{Matched: res.Matched(), Total: res.Total, Loading: s.lst.Loading(), Partial: res.Partial, Offset: offset, State: s.state()}
	if e := s.lst.Err(); e != nil {
		p.Note = e.Error()
	} else if il, ok := s.lst.(*itemList); ok && il.note != "" && !p.Loading {
		p.Note = il.note
	}
	for _, mt := range res.Range(offset, offset+limit) {
		it := s.lst.Item(mt.Index)
		pos := mt.Positions
		if len(pos) == 0 {
			if il, ok := s.lst.(*itemList); ok {
				for _, h := range il.highlights(mt.Index) {
					for r := h[0]; r < h[1]; r++ {
						pos = append(pos, r)
					}
				}
			}
		}
		_, sel := s.selected[key(it)]
		p.Rows = append(p.Rows, Row{Index: offset + len(p.Rows), Spans: render(it, pos, width, s.Spec.Format), Selected: sel})
	}
	p.Micros = time.Since(t0).Microseconds()
	return p, nil
}

// state returns the current state. The caller must hold s.mu.
func (s *Session) state() State {
	return State{
		Hidden: s.flags.Hidden, Ignored: s.flags.Ignored, Follow: s.flags.Follow,
		Regex: s.regex, Live: s.live, CanLive: s.Spec.Source == "grep",
		Search: s.search, Selected: len(s.selOrder),
	}
}

// At returns the item ranked at pos in the result of the last query.
func (s *Session) At(pos int) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.at(pos)
}

// at is like At, but the caller must hold s.mu.
func (s *Session) at(pos int) (Item, bool) {
	if s.res == nil {
		return Item{}, false
	}
	i := s.res.Index(pos)
	if i < 0 {
		return Item{}, false
	}
	return s.lst.Item(i), true
}

// Toggle flips the named toggle, which is "hidden", "ignored", "follow",
// "regex" or "live". It returns the new state. The next query uses the new
// list.
func (s *Session) Toggle(name string) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch name {
	case "hidden":
		s.flags.Hidden = !s.flags.Hidden
	case "ignored":
		s.flags.Ignored = !s.flags.Ignored
	case "follow":
		s.flags.Follow = !s.flags.Follow
	case "regex":
		s.regex = !s.regex
	case "live":
		if s.Spec.Source != "grep" {
			return s.state(), fmt.Errorf("only grep has a live mode")
		}
		// When live turns off, the pattern stays and the query filters its
		// matches.
		s.live = !s.live
		if s.live {
			return s.state(), nil
		}
		return s.state(), nil
	default:
		return s.state(), fmt.Errorf("unknown toggle %q", name)
	}
	if s.Spec.Source == "files" || s.Spec.Source == "grep" {
		s.relist()
	}
	return s.state(), nil
}

// Select changes the multi-selection and returns the new state. The how
// argument is one of these:
//
//   - "toggle" selects or unselects the item at pos.
//   - "all" selects every match of the last query. If they are all selected
//     already, it clears the selection.
//   - "clear" clears the selection.
func (s *Session) Select(how string, pos int) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch how {
	case "toggle":
		if it, ok := s.at(pos); ok {
			k := key(it)
			if _, on := s.selected[k]; on {
				s.unselect(k)
			} else {
				s.selected[k] = len(s.selOrder)
				s.selOrder = append(s.selOrder, it)
			}
		}
	case "all":
		if s.res == nil {
			break
		}
		n := s.res.Matched()
		all := true
		for p := 0; p < n && all; p++ {
			if it, ok := s.at(p); ok {
				_, all = s.selected[key(it)]
			}
		}
		if all && n > 0 {
			s.selected, s.selOrder = map[string]int{}, nil
			break
		}
		for p := 0; p < n; p++ {
			if it, ok := s.at(p); ok {
				if _, on := s.selected[key(it)]; !on {
					s.selected[key(it)] = len(s.selOrder)
					s.selOrder = append(s.selOrder, it)
				}
			}
		}
	case "clear":
		s.selected, s.selOrder = map[string]int{}, nil
	}
	return s.state()
}

// unselect removes the item with key k from the selection.
func (s *Session) unselect(k string) {
	delete(s.selected, k)
	out := s.selOrder[:0]
	for _, it := range s.selOrder {
		if key(it) != k {
			out = append(out, it)
		}
	}
	s.selOrder = out
	for i, it := range s.selOrder {
		s.selected[key(it)] = i
	}
}

// Chosen returns the items that Enter acts on. These are the selected items,
// or the item at pos if none are selected.
func (s *Session) Chosen(pos int) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.selOrder) > 0 {
		return append([]Item(nil), s.selOrder...)
	}
	if it, ok := s.at(pos); ok {
		return []Item{it}
	}
	return nil
}

// All returns up to limit matches of the last query, best first.
func (s *Session) All(limit int) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.res == nil {
		return nil
	}
	var out []Item
	for _, m := range s.res.Range(0, limit) {
		out = append(out, s.lst.Item(m.Index))
	}
	return out
}

// Snapshot returns the last query and the current state, so that the picker
// can be resumed.
func (s *Session) Snapshot() (query string, st State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.query, s.state()
}

// key returns a string that identifies an item in any list.
func key(it Item) string {
	return it.Kind + "\x00" + it.Path + "\x00" + strconv.Itoa(it.Line) + "\x00" + it.Text
}

// Await waits until the list for query q is complete, for at most the given
// time. In live grep, it starts the search for q. It returns early if ctx is
// cancelled.
//
// A query made after Await sees everything found so far. Waiting a few
// milliseconds lets a picker draw its first results at once, instead of a
// loading screen.
func (s *Session) Await(ctx context.Context, q string, wait time.Duration) {
	if wait <= 0 {
		return
	}
	s.mu.Lock()
	if s.live && q != s.search {
		s.search = q
		s.relist()
	}
	done := s.lst.Done()
	s.mu.Unlock()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	case <-ctx.Done():
	}
}
