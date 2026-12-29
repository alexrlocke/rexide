// Package preview renders the picker's previews. A preview is a window of a
// file's lines, as styled spans.
//
// Colours come from bat, which runs in the background. Until they are ready,
// the preview is plain text and marked as pending, so a caller never waits for
// bat.
package preview

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/alexrlocke/rexide/internal/picker"
	"github.com/mattn/go-runewidth"
)

// Preview is the content of the preview window.
type Preview struct {
	// Title is the text for the {preview} token in the window's title.
	Title string `json:"title"`
	// Kind is "file", "text", "dir", "binary" or "missing". The server also
	// uses "none" when there is no item to preview.
	Kind string `json:"kind"`
	// Lines holds the visible lines. First is the 1-based number of the first.
	Lines [][]picker.Span `json:"lines"`
	First int             `json:"first"`
	// Focus is the line to highlight, such as a grep match, or 0 for none.
	Focus int `json:"focus,omitempty"`
	// Total is the number of lines in the file, if known.
	Total int `json:"total"`
	// Pending reports whether colours are still being prepared. If so, ask
	// again later.
	Pending bool  `json:"pending,omitempty"`
	Micros  int64 `json:"us"`
}

// Previewer renders previews and caches coloured files. It is safe for
// concurrent use.
type Previewer struct {
	// Bat is the bat binary. If empty, previews are plain text.
	Bat string
	// Theme is the value for bat's --theme flag. If empty, it is "ansi",
	// which uses the terminal's palette, so previews match the Rex theme.
	Theme string
	// TabWidth is the number of columns in a tab. Zero means 4.
	TabWidth int
	// MaxBytes is how much of a file to read. Zero means 1 MiB.
	MaxBytes int64

	mu      sync.Mutex
	cache   map[string]*entry
	order   []string
	running map[string]bool
	// sem limits the number of bat processes that run at once.
	sem chan struct{}
}

// entry is one coloured file in the cache.
type entry struct {
	lines [][]picker.Span
	used  time.Time
}

// cacheSize is the number of coloured files to keep.
const cacheSize = 256

// New returns a previewer that uses the given bat binary. If bat is empty,
// previews are plain text.
func New(bat string) *Previewer {
	return &Previewer{Bat: bat, cache: map[string]*entry{}, running: map[string]bool{}, sem: make(chan struct{}, 3)}
}

// Request describes a preview: the item, and the window to show it in.
type Request struct {
	Item   picker.Item
	Root   string
	Width  int
	Height int
	// Top is the 1-based number of the first line to show. Zero places the
	// item's line a third of the way down the window.
	Top int
}

// Get returns the preview for req.
func (p *Previewer) Get(req Request) Preview {
	t0 := time.Now()
	pv := p.get(req)
	pv.Micros = time.Since(t0).Microseconds()
	return pv
}

func (p *Previewer) get(req Request) Preview {
	it := req.Item
	abs := it.Abs(req.Root)
	if abs == "" {
		text := it.Preview
		if text == "" {
			text = it.Text
			if it.Detail != "" {
				text += "\n\n" + it.Detail
			}
		}
		lines := plainLines([]byte(text), p.tab())
		return window(Preview{Title: firstLine(it.Text), Kind: "text"}, lines, req, 0)
	}
	title := it.Path
	fi, err := os.Stat(abs)
	if err != nil {
		return Preview{Title: title, Kind: "missing", Lines: [][]picker.Span{{{Text: "not found: " + abs, Style: "dim"}}}}
	}
	if fi.IsDir() {
		return window(Preview{Title: title + "/", Kind: "dir"}, dirLines(abs), req, 0)
	}
	data, err := readHead(abs, p.maxBytes())
	if err != nil {
		return Preview{Title: title, Kind: "missing", Lines: [][]picker.Span{{{Text: err.Error(), Style: "dim"}}}}
	}
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return Preview{Title: title, Kind: "binary", Lines: [][]picker.Span{{{Text: fmt.Sprintf("binary file, %s", size(fi.Size())), Style: "dim"}}}}
	}
	focus := it.Line
	k := cacheKey(abs, fi)
	p.mu.Lock()
	e := p.cache[k]
	if e != nil {
		e.used = time.Now()
	}
	p.mu.Unlock()
	if e != nil {
		return window(Preview{Title: title, Kind: "file", Focus: focus}, e.lines, req, focus)
	}
	pv := window(Preview{Title: title, Kind: "file", Focus: focus}, plainLines(data, p.tab()), req, focus)
	if p.Bat != "" && p.start(k, abs, true) {
		pv.Pending = true
	}
	return pv
}

// Prefetch colours files in the background, as long as bat is not busy.
func (p *Previewer) Prefetch(paths []string) {
	if p.Bat == "" {
		return
	}
	for _, abs := range paths {
		fi, err := os.Stat(abs)
		if err != nil || fi.IsDir() || fi.Size() > p.maxBytes() {
			continue
		}
		p.start(cacheKey(abs, fi), abs, false)
	}
}

// start colours the file at abs in the background, unless it is cached or in
// progress. If wait is false, start gives up when too many bat processes are
// running. It reports whether colours are on the way.
func (p *Previewer) start(k, abs string, wait bool) bool {
	p.mu.Lock()
	if p.cache[k] != nil {
		p.mu.Unlock()
		return false
	}
	if p.running[k] {
		p.mu.Unlock()
		return true
	}
	if !wait {
		select {
		case p.sem <- struct{}{}:
		default:
			p.mu.Unlock()
			return false
		}
	}
	p.running[k] = true
	p.mu.Unlock()
	go func() {
		if wait {
			p.sem <- struct{}{}
		}
		lines, err := p.bat(abs)
		<-p.sem
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.running, k)
		if err != nil {
			// bat failed, so cache the plain text to avoid running it again.
			data, rerr := readHead(abs, p.maxBytes())
			if rerr != nil {
				return
			}
			lines = plainLines(data, p.tab())
		}
		p.cache[k] = &entry{lines: lines, used: time.Now()}
		p.order = append(p.order, k)
		p.evict()
	}()
	return true
}

// evict removes old entries from the cache.
func (p *Previewer) evict() {
	if len(p.cache) <= cacheSize {
		return
	}
	sort.Slice(p.order, func(i, j int) bool { return p.cache[p.order[i]].used.Before(p.cache[p.order[j]].used) })
	for len(p.cache) > cacheSize {
		delete(p.cache, p.order[0])
		p.order = p.order[1:]
	}
}

// Cached reports whether the colours of the file at abs are in the cache.
func (p *Previewer) Cached(abs string) bool {
	fi, err := os.Stat(abs)
	if err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cache[cacheKey(abs, fi)] != nil
}

// bat runs bat on the file at abs and returns the coloured lines.
func (p *Previewer) bat(abs string) ([][]picker.Span, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	argv := []string{"--color=always", "--style=plain", "--paging=never", "--wrap=never", "--line-range=:5000", "--tabs=" + strconv.Itoa(p.tab())}
	argv = append(argv, "--theme="+cmp.Or(p.Theme, "ansi"), "--", abs)
	cmd := exec.CommandContext(ctx, p.Bat, argv...)
	cmd.Env = append(os.Environ(), "COLORTERM=truecolor", "BAT_PAGER=")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return ParseANSI(out, p.tab()), nil
}

func (p *Previewer) tab() int {
	if p.TabWidth > 0 {
		return p.TabWidth
	}
	return 4
}

func (p *Previewer) maxBytes() int64 {
	if p.MaxBytes > 0 {
		return p.MaxBytes
	}
	return 1 << 20
}

// cacheKey identifies a version of the file at abs.
func cacheKey(abs string, fi os.FileInfo) string {
	return abs + "\x00" + strconv.FormatInt(fi.ModTime().UnixNano(), 10) + "\x00" + strconv.FormatInt(fi.Size(), 10)
}

// window fills in pv.Lines with the part of lines that req asks for. It starts
// at req.Top, or places the focus line a third of the way down. Each line is
// cut to the requested width.
func window(pv Preview, lines [][]picker.Span, req Request, focus int) Preview {
	pv.Total = len(lines)
	h := max(req.Height, 1)
	top := req.Top
	if top <= 0 {
		top = 1
		if focus > 0 {
			top = max(1, focus-h/3)
		}
	}
	top = min(top, max(1, len(lines)-h+1))
	pv.First = top
	for i := top - 1; i < len(lines) && i < top-1+h; i++ {
		pv.Lines = append(pv.Lines, clip(lines[i], req.Width))
	}
	return pv
}

// clip cuts spans to width cells.
func clip(spans []picker.Span, width int) []picker.Span {
	if width <= 0 {
		return spans
	}
	out := []picker.Span{} // [] in JSON, as for the lines (see plainLines)
	w := 0
	for _, s := range spans {
		sw := runewidth.StringWidth(s.Text)
		if w+sw <= width {
			out = append(out, s)
			w += sw
			continue
		}
		var b strings.Builder
		for _, r := range s.Text {
			rw := runewidth.RuneWidth(r)
			if w+rw > width {
				break
			}
			b.WriteRune(r)
			w += rw
		}
		if b.Len() > 0 {
			s.Text = b.String()
			out = append(out, s)
		}
		break
	}
	return out
}

// readHead returns up to limit bytes from the start of the file at abs.
func readHead(abs string, limit int64) ([]byte, error) {
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, limit)
	n, err := f.Read(buf)
	if err != nil && n == 0 && err.Error() != "EOF" {
		return nil, err
	}
	for n < len(buf) {
		m, err := f.Read(buf[n:])
		n += m
		if err != nil || m == 0 {
			break
		}
	}
	return buf[:n], nil
}

// plainLines splits text into lines of one span each, with tabs expanded.
func plainLines(data []byte, tab int) [][]picker.Span {
	text := strings.TrimRight(string(data), "\n")
	var out [][]picker.Span
	for line := range strings.SplitSeq(text, "\n") {
		line = expandTabs(strings.TrimRight(line, "\r"), tab)
		if line == "" {
			out = append(out, []picker.Span{}) // [] in JSON: null would be a hole in a Lua list
		} else {
			out = append(out, []picker.Span{{Text: line}})
		}
	}
	return out
}

// expandTabs replaces the tabs in s with spaces, up to the next tab stop.
func expandTabs(s string, tab int) string {
	if !strings.ContainsRune(s, '\t') && utf8.ValidString(s) {
		return clean(s)
	}
	var b strings.Builder
	col := 0
	for _, r := range s {
		if r == '\t' {
			n := tab - col%tab
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			r = '?'
		}
		b.WriteRune(r)
		col += runewidth.RuneWidth(r)
	}
	return b.String()
}

// clean replaces the control characters in s.
func clean(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f {
			return strings.Map(func(r rune) rune {
				if r < 0x20 || r == 0x7f {
					return '?'
				}
				return r
			}, s)
		}
	}
	return s
}

// dirLines returns a listing of the directory at abs.
func dirLines(abs string) [][]picker.Span {
	entries, err := os.ReadDir(abs)
	if err != nil {
		return [][]picker.Span{{{Text: err.Error(), Style: "dim"}}}
	}
	var out [][]picker.Span
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, []picker.Span{{Text: e.Name() + "/", Style: "dir"}})
		} else {
			out = append(out, []picker.Span{{Text: e.Name()}})
		}
	}
	return out
}

// firstLine returns s up to its first newline.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// size formats a number of bytes for display.
func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// Base returns the last element of p, for use in a title.
func Base(p string) string { return filepath.Base(p) }
