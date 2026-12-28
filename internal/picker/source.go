package picker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/alexrlocke/rexide/internal/index"
	"github.com/alexrlocke/rexide/internal/match"
)

// Spec describes what a picker lists and how. The Rex module sends it after
// resolving the user's config for the source.
type Spec struct {
	// Source is the kind of list: "files", "grep", "git_status", "cmd",
	// "jsonl" or "items". The server also accepts "buffers" and "recent", and
	// turns them into items.
	Source string `json:"source"`
	// Name is the name of the source in the config, such as "todo". It is used
	// to resume the picker.
	Name  string `json:"name"`
	Title string `json:"title"`
	// Root is the directory where files are listed and commands run.
	Root string `json:"root"`
	// Cmd is the command that a cmd or jsonl source runs.
	Cmd []string `json:"cmd,omitempty"`
	// Args holds extra rg arguments for grep. Search is a fixed pattern to
	// search for when the picker opens. Setting it turns live mode off.
	Args   []string `json:"args,omitempty"`
	Search string   `json:"search,omitempty"`
	// Items holds the items of an items source.
	Items []Item `json:"items,omitempty"`
	// As says how to read each line of a cmd source. "file" is a path, "grep"
	// is path:line:col:text, and "item" is plain text. The default is "item".
	As string `json:"as,omitempty"`
	// Live makes the query the pattern that grep searches for. The default is
	// true unless Search is set.
	Live    *bool `json:"live,omitempty"`
	Hidden  bool  `json:"hidden,omitempty"`
	Ignored bool  `json:"ignored,omitempty"`
	Follow  bool  `json:"follow,omitempty"`
	// Regex treats the grep pattern as a regular expression instead of fixed
	// text. The default is true.
	Regex *bool `json:"regex,omitempty"`
	// Filter narrows the recent source. Cwd keeps only files under the root.
	Filter struct {
		Cwd bool `json:"cwd"`
	} `json:"filter"`
	Matcher MatcherOptions `json:"matcher"`
	Format  Format         `json:"format"`
}

// MatcherOptions controls how a query matches and ranks items. It is matcher
// in the config.
type MatcherOptions struct {
	// Smartcase ignores case unless the query has an upper-case letter. If
	// false, case is always ignored. The default is true.
	Smartcase *bool `json:"smartcase,omitempty"`
	// FilenameBonus ranks matches in the file name higher. The default is
	// true.
	FilenameBonus *bool `json:"filename_bonus,omitempty"`
	// Frecency ranks files higher if you pick them often or picked them
	// recently. The default is true.
	Frecency *bool `json:"frecency,omitempty"`
}

// boolOr returns the value of b, or def if b is nil.
func boolOr(b *bool, def bool) bool {
	if b == nil {
		return def
	}
	return *b
}

// list is a source's items, ready for a session to rank.
type list interface {
	Matcher() *match.Matcher
	Item(i int) Item
	Loading() bool
	// Done returns a channel that is closed when the list is complete.
	Done() <-chan struct{}
	Err() error
}

// fileList is a list backed by a cached file index.
type fileList struct{ ix *index.Index }

func (l fileList) Matcher() *match.Matcher { return l.ix.Matcher }
func (l fileList) Item(i int) Item {
	t := l.ix.Items.Text(i)
	return Item{Text: t, Kind: KindFile, Path: t}
}
func (l fileList) Loading() bool         { return l.ix.Loading() }
func (l fileList) Done() <-chan struct{} { return l.ix.Done() }
func (l fileList) Err() error {
	if l.ix.Loading() {
		return nil
	}
	return l.ix.Err()
}

// itemList is a list that a source fills, possibly while it is searched.
type itemList struct {
	items   *match.Items
	matcher *match.Matcher
	mu      sync.RWMutex
	meta    []Item
	// hl holds the highlights to draw when the query matches nothing itself,
	// such as the matches that rg reports. They are rune ranges of the text of
	// each item, keyed by item index.
	hl   map[int][][2]int
	done chan struct{}
	err  error
	// note is shown in place of results, such as a command's error output.
	note   string
	cancel context.CancelFunc
}

func newItemList(scheme match.Scheme) *itemList {
	items := &match.Items{}
	return &itemList{items: items, matcher: match.NewMatcher(items, scheme), done: make(chan struct{}), hl: map[int][][2]int{}}
}

// add appends items and their highlights to the list.
func (l *itemList) add(batch []Item, hl [][][2]int) {
	l.mu.Lock()
	n := len(l.meta)
	l.meta = append(l.meta, batch...)
	for i, h := range hl {
		if len(h) > 0 {
			l.hl[n+i] = h
		}
	}
	l.mu.Unlock()
	texts := make([]string, len(batch))
	for i, it := range batch {
		texts[i] = it.Text
	}
	l.items.Add(texts...)
}

// finish marks the list as complete.
func (l *itemList) finish(err error) {
	l.err = err
	close(l.done)
}

func (l *itemList) Matcher() *match.Matcher { return l.matcher }
func (l *itemList) Item(i int) Item {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.meta[i]
}
func (l *itemList) highlights(i int) [][2]int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.hl[i]
}
func (l *itemList) Done() <-chan struct{} { return l.done }

func (l *itemList) Loading() bool {
	select {
	case <-l.done:
		return false
	default:
		return true
	}
}
func (l *itemList) Err() error {
	if l.Loading() {
		return nil
	}
	return l.err
}
func (l *itemList) stop() {
	if l.cancel != nil {
		l.cancel()
	}
}

// staticList returns a complete list of the given items.
func staticList(items []Item, scheme match.Scheme) *itemList {
	l := newItemList(scheme)
	l.add(items, nil)
	l.finish(nil)
	return l
}

// Tools holds the external programs that sources run.
type Tools struct {
	// Rg is the rg binary, or "" to fall back to grep.
	Rg string
	// Git is the git binary. If empty, "git" is used.
	Git string
}

// maxGrep is the most matches that a grep lists.
const maxGrep = 20000

// grepList returns a list of the matches of pattern in root. It uses rg, or
// grep if rg is not available.
func grepList(tools Tools, root, pattern string, args []string, regex bool, f index.Flags) *itemList {
	l := newItemList(match.SchemeDefault)
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	go func() {
		defer cancel()
		l.finish(runGrep(ctx, tools, root, pattern, args, regex, f, l))
	}()
	return l
}

// runGrep searches for pattern in root and adds the matches to l.
func runGrep(ctx context.Context, tools Tools, root, pattern string, extra []string, regex bool, f index.Flags, l *itemList) error {
	var argv []string
	if tools.Rg != "" {
		argv = []string{tools.Rg, "--json", "--smart-case", "--max-columns", "500", "--max-columns-preview"}
		if !regex {
			argv = append(argv, "--fixed-strings")
		}
		if f.Hidden {
			argv = append(argv, "--hidden", "--glob", "!.git")
		}
		if f.Ignored {
			argv = append(argv, "--no-ignore")
		}
		if f.Follow {
			argv = append(argv, "--follow")
		}
		argv = append(argv, extra...)
		argv = append(argv, "--", pattern)
	} else {
		argv = []string{"grep", "-rnI", "--exclude-dir=.git"}
		if !regex {
			argv = append(argv, "-F")
		} else {
			argv = append(argv, "-E")
		}
		if strings.ToLower(pattern) == pattern {
			argv = append(argv, "-i")
		}
		argv = append(argv, "-e", pattern, ".")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var batch []Item
	var hls [][][2]int
	n := 0
	flush := func() {
		l.add(batch, hls)
		batch, hls = batch[:0], hls[:0]
	}
	for sc.Scan() {
		var it Item
		var hl [][2]int
		var ok bool
		if tools.Rg != "" {
			it, hl, ok = parseRgJSON(sc.Bytes())
		} else {
			it, ok = parseGrepLine(strings.TrimPrefix(sc.Text(), "./"), false)
		}
		if !ok {
			continue
		}
		batch = append(batch, it)
		hls = append(hls, hl)
		n++
		if len(batch) >= min(512, 32<<(n/2048)) {
			flush()
		}
		if n >= maxGrep {
			cmd.Process.Kill()
			break
		}
	}
	flush()
	if err := cmd.Wait(); err != nil && ctx.Err() == nil && n < maxGrep {
		// Exit status 1 means no match. Status 2 means that some files could
		// not be read, but any matches are still valid.
		if ee, ok := err.(*exec.ExitError); ok && (ee.ExitCode() == 1 || (ee.ExitCode() == 2 && n > 0)) {
			return nil
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		l.note = firstLine(msg)
		return nil
	}
	return nil
}

// firstLine returns s up to its first newline.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// rgText is a string in rg's JSON output.
type rgText struct {
	Text  string `json:"text"`
	Bytes string `json:"bytes"`
}

// rgMessage is one line of rg's JSON output.
type rgMessage struct {
	Type string `json:"type"`
	Data struct {
		Path       rgText `json:"path"`
		Lines      rgText `json:"lines"`
		LineNumber int    `json:"line_number"`
		Submatches []struct {
			Start int `json:"start"`
			End   int `json:"end"`
		} `json:"submatches"`
	} `json:"data"`
}

// parseRgJSON parses a match from "rg --json". It returns the item and the
// matched parts as rune ranges of the item's text. The result is false if the
// line is not a match.
func parseRgJSON(line []byte) (Item, [][2]int, bool) {
	if !bytes.Contains(line[:min(len(line), 20)], []byte(`"match"`)) {
		return Item{}, nil, false
	}
	var m rgMessage
	if err := json.Unmarshal(line, &m); err != nil || m.Type != "match" || m.Data.Path.Text == "" {
		return Item{}, nil, false
	}
	text := strings.TrimRight(m.Data.Lines.Text, "\r\n")
	col := 1
	if len(m.Data.Submatches) > 0 {
		col = utf8.RuneCountInString(text[:min(m.Data.Submatches[0].Start, len(text))]) + 1
	}
	path := strings.TrimPrefix(m.Data.Path.Text, "./")
	prefix := path + ":" + strconv.Itoa(m.Data.LineNumber) + ":" + strconv.Itoa(col) + ":"
	pre := utf8.RuneCountInString(prefix)
	var hl [][2]int
	for _, sm := range m.Data.Submatches {
		s, e := min(sm.Start, len(text)), min(sm.End, len(text))
		hl = append(hl, [2]int{pre + utf8.RuneCountInString(text[:s]), pre + utf8.RuneCountInString(text[:e])})
	}
	return Item{Text: prefix + text, Kind: KindMatch, Path: path, Line: m.Data.LineNumber, Col: col}, hl, true
}

// parseGrepLine parses a line of the form "path:line:text" or
// "path:line:col:text".
func parseGrepLine(s string, withCol bool) (Item, bool) {
	parts := strings.SplitN(s, ":", 4)
	if len(parts) < 3 {
		return Item{}, false
	}
	ln, err := strconv.Atoi(parts[1])
	if err != nil {
		return Item{}, false
	}
	col := 0
	text := strings.Join(parts[2:], ":")
	if len(parts) == 4 {
		if c, err := strconv.Atoi(parts[2]); err == nil {
			col, text = c, parts[3]
		}
	}
	_ = withCol
	loc := parts[0] + ":" + strconv.Itoa(ln) + ":"
	if col > 0 {
		loc += strconv.Itoa(col) + ":"
	}
	return Item{Text: loc + text, Kind: KindMatch, Path: parts[0], Line: ln, Col: col}, true
}

// cmdList runs a command in root and returns a list with an item for each line
// of its output. The as argument says how to read a line. It is one of the
// values of Spec.As, or "jsonl".
func cmdList(argv []string, root, as string) *itemList {
	scheme := match.SchemeDefault
	if as == "file" {
		scheme = match.SchemePath
	}
	l := newItemList(scheme)
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	go func() {
		defer cancel()
		if len(argv) == 0 {
			l.finish(fmt.Errorf("the source has no cmd"))
			return
		}
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			l.finish(err)
			return
		}
		if err := cmd.Start(); err != nil {
			l.finish(err)
			return
		}
		n := readItems(out, as, l)
		if err := cmd.Wait(); err != nil && ctx.Err() == nil && n == 0 {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = err.Error()
			}
			l.note = firstLine(msg)
		}
		l.finish(nil)
	}()
	return l
}

// readItems adds an item to l for each line of r, and returns the number
// added.
func readItems(r io.Reader, as string, l *itemList) int {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var batch []Item
	n := 0
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		it, ok := lineItem(line, as)
		if !ok {
			continue
		}
		batch = append(batch, it)
		n++
		if len(batch) >= min(1024, 64<<(n/4096)) {
			l.add(batch, nil)
			batch = batch[:0]
		}
	}
	l.add(batch, nil)
	return n
}

// lineItem converts one line of output to an item.
func lineItem(line, as string) (Item, bool) {
	switch as {
	case "file":
		p := strings.TrimPrefix(line, "./")
		return Item{Text: p, Kind: KindFile, Path: p}, true
	case "grep":
		return parseGrepLine(strings.TrimPrefix(line, "./"), true)
	case "jsonl":
		var it Item
		if err := json.Unmarshal([]byte(line), &it); err != nil {
			return Item{}, false
		}
		return normalize(it), it.Text != "" || it.Path != ""
	}
	return Item{Text: line, Kind: KindItem}, true
}

// normalize fills in the text and kind of an item if they are missing.
func normalize(it Item) Item {
	if it.Text == "" {
		it.Text = it.Path
		if it.Line > 0 {
			it.Text += ":" + strconv.Itoa(it.Line)
		}
	}
	if it.Kind == "" {
		switch {
		case it.Path != "" && it.EndLine > 0:
			it.Kind = KindRange
		case it.Path != "" && it.Line > 0:
			it.Kind = KindMatch
		case it.Path != "":
			it.Kind = KindFile
		default:
			it.Kind = KindItem
		}
	}
	return it
}

// gitStatusList returns a list of the files that git status reports for the
// work tree containing root.
func gitStatusList(tools Tools, root string) *itemList {
	l := newItemList(match.SchemePath)
	go func() {
		git := tools.Git
		if git == "" {
			git = "git"
		}
		top, err := exec.Command(git, "-C", root, "rev-parse", "--show-toplevel").Output()
		if err != nil {
			l.note = "not in a git work tree"
			l.finish(nil)
			return
		}
		topDir := strings.TrimSpace(string(top))
		// git reports the top directory with symlinks resolved. On macOS, for
		// example, /tmp becomes /private/tmp. Resolve root in the same way
		// before comparing them.
		base := root
		if r, err := filepath.EvalSymlinks(root); err == nil {
			base = r
		}
		out, err := exec.Command(git, "-C", root, "status", "--porcelain=v1", "-z", "-uall").Output()
		if err != nil {
			l.finish(err)
			return
		}
		var items []Item
		fields := strings.Split(string(out), "\x00")
		for i := 0; i < len(fields); i++ {
			f := fields[i]
			if len(f) < 4 {
				continue
			}
			st, p := f[:2], f[3:]
			if st[0] == 'R' || st[0] == 'C' {
				i++ // the old name follows
			}
			abs := filepath.Join(topDir, p)
			rel, err := filepath.Rel(base, abs)
			if err != nil {
				rel = abs
			}
			items = append(items, Item{Text: rel, Kind: KindFile, Path: rel, Mark: strings.ReplaceAll(st, " ", "·")})
		}
		l.add(items, nil)
		l.finish(nil)
	}()
	return l
}

// ReadItems reads an item from each line of r. The as argument is one of the
// values accepted by Spec.As, or "jsonl".
func ReadItems(r io.Reader, as string) []Item {
	l := newItemList(match.SchemeDefault)
	readItems(r, as, l)
	return l.meta
}

// exists reports whether p names an existing file.
func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
