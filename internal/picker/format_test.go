package picker

import (
	"strings"
	"testing"
)

// show renders spans as text, such as "{dir}a/b/ {file}c.go". Matched runs are
// in [brackets], and other styles are named where they start.
func show(spans []Span) string {
	var b strings.Builder
	for _, s := range spans {
		switch s.Style {
		case "match":
			b.WriteString("[" + s.Text + "]")
		case "", "file":
			b.WriteString(s.Text)
		default:
			b.WriteString("{" + s.Style + "}" + s.Text)
		}
	}
	return b.String()
}

func TestRender(t *testing.T) {
	cases := []struct {
		name  string
		item  Item
		pos   []int
		width int
		f     Format
		want  string
	}{
		{
			name: "a path with its match", width: 40,
			item: Item{Text: "src/app/main.go", Kind: KindFile, Path: "src/app/main.go"},
			pos:  []int{8, 9, 10, 11},
			want: "{dir}src/app/[main].go",
		},
		{
			name: "a long path is cut on the left, keeping the file name", width: 20,
			item: Item{Text: "very/long/directory/name/main.go", Kind: KindFile, Path: "very/long/directory/name/main.go"},
			pos:  []int{25},
			want: "{dir}…/name/[m]ain.go",
		},
		{
			name: "center keeps the first directory and the end", width: 20,
			item: Item{Text: "very/long/directory/name/main.go", Kind: KindFile},
			f:    Format{Truncate: "center"},
			want: "{dir}very/…/name/main.go",
		},
		{
			name: "right keeps the start", width: 12,
			item: Item{Text: "very/long/directory/name/main.go", Kind: KindFile},
			f:    Format{Truncate: "right"},
			want: "{dir}very/long/d…",
		},
		{
			name: "filename first, then the directory", width: 40,
			item: Item{Text: "src/app/main.go", Kind: KindFile, Path: "src/app/main.go"},
			pos:  []int{0, 8},
			f:    Format{FilenameFirst: true},
			want: "[m]ain.go [s]{dir}rc/app",
		},
		{
			name: "a grep match: location, then the text with rg's highlight", width: 60,
			item: Item{Text: "a/b.go:12:5:\tfunc Hello() {", Kind: KindMatch, Path: "a/b.go", Line: 12, Col: 5},
			pos:  []int{18, 19, 20, 21, 22},
			want: "a/b.go{line}:12:5 func [Hello]() {",
		},
		{
			name: "git status mark", width: 40,
			item: Item{Text: "x.go", Kind: KindFile, Path: "x.go", Mark: "·M"},
			want: "{modified}·M x.go",
		},
		{
			name: "a plain item with detail", width: 40,
			item: Item{Text: "Open recent", Kind: KindItem, Detail: "ctrl+r"},
			pos:  []int{0},
			want: "[O]pen recent  {dim}ctrl+r",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := render(tc.item, tc.pos, tc.width, tc.f)
			if s := show(got); s != tc.want {
				t.Fatalf("render = %q, want %q", s, tc.want)
			}
			w := 0
			for _, s := range got {
				w += Width(s.Text)
			}
			if w > tc.width {
				t.Fatalf("render is %d cells, wider than %d", w, tc.width)
			}
		})
	}
}
