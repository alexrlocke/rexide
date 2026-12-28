package picker

import (
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// Format controls how file items are displayed. It is formatters.file in the
// config.
type Format struct {
	// FilenameFirst shows "name.go  dir/sub" instead of "dir/sub/name.go".
	FilenameFirst bool `json:"filename_first"`
	// Truncate says which part of a long path to cut. "left" is the default
	// and keeps the file name. "center" keeps both ends, and "right" keeps the
	// start.
	Truncate string `json:"truncate"`
	// Icons draws a Nerd Font icon for the file type before each file.
	Icons bool `json:"icons"`
}

// Row is one line of the list, ready to draw.
type Row struct {
	// Index is the item's position in the ranked results.
	Index int    `json:"i"`
	Spans []Span `json:"s"`
	// Selected reports whether the item is in the multi-selection.
	Selected bool `json:"sel,omitempty"`
}

// render returns the spans that draw an item in width cells. The rune offsets
// in pos are the matched characters of it.Text.
func render(it Item, pos []int, width int, f Format) []Span {
	var b spans
	if it.Mark != "" {
		b.add(it.Mark+" ", markStyle(it.Mark), "")
	}
	if f.Icons && (it.Kind == KindFile || it.Kind == KindMatch || it.Kind == KindRange) && it.Path != "" {
		g, c := Icon(it.Path)
		b.add(g+" ", "icon", c)
	}
	switch {
	case it.Label != "":
		b.text(it.Label, nil, width-b.width, "", "match")
	case it.Kind == KindMatch || it.Kind == KindRange:
		renderLine(&b, it, pos, width, f)
	case it.Kind == KindFile:
		renderPath(&b, it.Text, runeSet(pos), width-b.width, f)
	default:
		b.text(it.Text, byteMarks(it.Text, runeSet(pos)), width-b.width, "", "match")
	}
	if it.Detail != "" && b.width+2 < width {
		b.add("  ", "", "")
		b.text(it.Detail, nil, width-b.width, "dim", "dim")
	}
	return b.list
}

// renderLine draws a grep match as "path:line:col text". The offsets in pos
// refer to it.Text. For live grep that is "path:line:col:text", so the query
// can match the path too.
func renderLine(b *spans, it Item, pos []int, width int, f Format) {
	loc := it.Path
	if it.Line > 0 {
		loc += ":" + strconv.Itoa(it.Line)
	}
	if it.Col > 0 {
		loc += ":" + strconv.Itoa(it.Col)
	}
	// The location takes at most half of the row.
	locW := min(runewidth.StringWidth(loc), max((width-b.width)/2, 12))
	set := runeSet(pos)
	// The item's text starts with the location and a colon.
	prefix := utf8.RuneCountInString(loc) + 1
	if !strings.HasPrefix(it.Text, loc+":") {
		prefix = 0
	}
	if it.Text == loc {
		// There is nothing to show except the location.
		shown, sp := cut(loc, set, width-b.width, f.Truncate)
		b.text(shown, byteMarks(shown, sp), 1<<30, "file", "match")
		return
	}
	shown, shownPos := cut(loc, set, locW, f.Truncate)
	marks := byteMarks(shown, shownPos)
	// Draw the path, then :line:col in their own styles.
	p := strings.Index(shown, ":")
	if p < 0 {
		p = len(shown)
	}
	b.text(shown[:p], marks[:p], 1<<30, "file", "match")
	if p < len(shown) {
		b.text(shown[p:], marks[p:], 1<<30, "line", "match")
	}
	b.add(" ", "", "")
	text := it.Text
	var textPos map[int]bool
	if prefix > 0 {
		text = string([]rune(it.Text)[prefix:])
		textPos = map[int]bool{}
		for q := range set {
			if q >= prefix {
				textPos[q-prefix] = true
			}
		}
	} else {
		textPos = set
	}
	trimmed := strings.TrimLeft(text, " \t")
	lead := utf8.RuneCountInString(text) - utf8.RuneCountInString(trimmed)
	tp := map[int]bool{}
	for q := range textPos {
		if q >= lead {
			tp[q-lead] = true
		}
	}
	b.text(trimmed, byteMarks(trimmed, tp), width-b.width, "", "match")
}

// renderPath draws a file path in width cells.
func renderPath(b *spans, p string, pos map[int]bool, width int, f Format) {
	if f.FilenameFirst {
		slash := strings.LastIndexByte(p, '/')
		if slash >= 0 {
			name, dir := p[slash+1:], p[:slash]
			nameRunes := utf8.RuneCountInString(p[:slash+1])
			namePos, dirPos := map[int]bool{}, map[int]bool{}
			for q := range pos {
				if q >= nameRunes {
					namePos[q-nameRunes] = true
				} else {
					dirPos[q] = true
				}
			}
			b.text(name, byteMarks(name, namePos), width, "file", "match")
			rest := width - runewidth.StringWidth(name) - 1
			if rest > 3 {
				b.add(" ", "", "")
				shown, sp := cut(dir, dirPos, rest, f.Truncate)
				b.text(shown, byteMarks(shown, sp), 1<<30, "dir", "match")
			}
			return
		}
	}
	shown, shownPos := cut(p, pos, width, f.Truncate)
	slash := strings.LastIndexByte(shown, '/')
	marks := byteMarks(shown, shownPos)
	b.text(shown[:slash+1], marks[:slash+1], 1<<30, "dir", "match")
	b.text(shown[slash+1:], marks[slash+1:], 1<<30, "file", "match")
}

// markStyle returns the style for a git status mark.
func markStyle(m string) string {
	switch strings.TrimSpace(m)[:1] {
	case "A":
		return "added"
	case "D":
		return "deleted"
	case "?":
		return "untracked"
	case "%":
		return "dim"
	}
	return "modified"
}

// cut shortens s to fit in width cells, and marks the cut with "…". The
// truncate argument is one of the values of Format.Truncate. The rune offsets
// in pos refer to s, and cut returns them mapped to the result.
func cut(s string, pos map[int]bool, width int, truncate string) (string, map[int]bool) {
	if width <= 0 {
		return "", nil
	}
	if runewidth.StringWidth(s) <= width {
		return s, pos
	}
	runes := []rune(s)
	switch truncate {
	case "right":
		w, end := 0, 0
		for end < len(runes) {
			cw := runewidth.RuneWidth(runes[end])
			if w+cw > width-1 {
				break
			}
			w += cw
			end++
		}
		return string(runes[:end]) + "…", keep(pos, 0, end, 0)
	case "center":
		// Keep the start up to the first "/", and as much of the end as fits.
		head := 0
		if i := strings.IndexByte(s, '/'); i >= 0 && runewidth.StringWidth(s[:i+1])+2 < width/2 {
			head = utf8.RuneCountInString(s[:i+1])
		}
		w, start := runewidth.StringWidth(string(runes[:head])), len(runes)
		for start > head {
			cw := runewidth.RuneWidth(runes[start-1])
			if w+cw > width-1 {
				break
			}
			w += cw
			start--
		}
		// Move the cut forward to the next "/" if that keeps the file name.
		base := utf8.RuneCountInString(s[:strings.LastIndexByte(s, '/')+1])
		for i := start; i < len(runes) && i < base; i++ {
			if runes[i] == '/' {
				start = i
				break
			}
		}
		out := string(runes[:head]) + "…" + string(runes[start:])
		m := keep(pos, 0, head, 0)
		for q := range keep(pos, start, len(runes), head+1-start) {
			if m == nil {
				m = map[int]bool{}
			}
			m[q] = true
		}
		return out, m
	}
	// Cut on the left, keeping the longest end that fits beside the "…".
	w, start := 0, len(runes)
	for start > 0 {
		cw := runewidth.RuneWidth(runes[start-1])
		if w+cw > width-1 {
			break
		}
		w += cw
		start--
	}
	// Move the cut forward to the next "/" if that keeps the whole file name.
	base := utf8.RuneCountInString(s[:strings.LastIndexByte(s, '/')+1])
	for i := start; i < len(runes) && i < base; i++ {
		if runes[i] == '/' {
			start = i
			break
		}
	}
	return "…" + string(runes[start:]), keep(pos, start, len(runes), 1-start)
}

// keep returns the positions in [from, to), moved by shift.
func keep(pos map[int]bool, from, to, shift int) map[int]bool {
	if pos == nil {
		return nil
	}
	out := map[int]bool{}
	for q := range pos {
		if q >= from && q < to {
			out[q+shift] = true
		}
	}
	return out
}

// runeSet returns rune positions as a set.
func runeSet(pos []int) map[int]bool {
	if len(pos) == 0 {
		return nil
	}
	m := make(map[int]bool, len(pos))
	for _, p := range pos {
		m[p] = true
	}
	return m
}

// byteMarks reports, for each byte of s, whether its rune is in pos.
func byteMarks(s string, pos map[int]bool) []bool {
	marks := make([]bool, len(s))
	if pos == nil {
		return marks
	}
	r := 0
	for i := range s {
		if pos[r] {
			_, size := utf8.DecodeRuneInString(s[i:])
			for k := i; k < i+size; k++ {
				marks[k] = true
			}
		}
		r++
	}
	return marks
}

// spans builds a list of spans, joining text of the same style and counting
// the cells used.
type spans struct {
	list  []Span
	width int
}

// add appends text in the given style, joining it to the last span if the
// style is the same.
func (b *spans) add(text, style, fg string) {
	if text == "" {
		return
	}
	b.width += runewidth.StringWidth(text)
	if n := len(b.list); n > 0 && b.list[n-1].Style == style && b.list[n-1].Fg == fg {
		b.list[n-1].Text += text
		return
	}
	b.list = append(b.list, Span{Text: text, Style: style, Fg: fg})
}

// text appends s in at most maxCells cells. Marked bytes use the mark style
// and the others use the base style. Tabs become spaces, and control
// characters become "?".
func (b *spans) text(s string, marks []bool, maxCells int, base, mark string) {
	var cur strings.Builder
	curMarked := false
	cells := 0
	flush := func() {
		st := base
		if curMarked {
			st = mark
		}
		b.add(cur.String(), st, "")
		cur.Reset()
	}
	for i, r := range s {
		m := marks != nil && i < len(marks) && marks[i]
		if m != curMarked {
			flush()
			curMarked = m
		}
		switch {
		case r == '\t':
			r = ' '
		case r < 0x20 || r == 0x7f || r == utf8.RuneError:
			r = '?'
		}
		w := runewidth.RuneWidth(r)
		if cells+w > maxCells {
			break
		}
		cur.WriteRune(r)
		cells += w
	}
	flush()
}

// Width returns the width of s in terminal cells.
func Width(s string) int { return runewidth.StringWidth(s) }

// ext returns the extension of p in lower case, without the dot.
func ext(p string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))
}
