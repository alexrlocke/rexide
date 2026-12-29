package preview

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alexrlocke/rexide/internal/picker"
)

// text renders preview lines as text. Coloured runs appear as <#rrggbb:text>.
func text(lines [][]picker.Span) string {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		for _, s := range l {
			if s.Fg != "" {
				b.WriteString("<" + s.Fg + ":" + s.Text + ">")
			} else {
				b.WriteString(s.Text)
			}
		}
	}
	return b.String()
}

func TestParseANSI(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{name: "truecolor runs", in: "\x1b[38;2;255;0;0mred\x1b[0m plain", want: "<#ff0000:red> plain"},
		{name: "256 colours and resets across lines", in: "\x1b[38;5;196mx\ny\x1b[39mz", want: "<196:x>\n<196:y>z"},
		{name: "basic and bright colours", in: "\x1b[34mx\x1b[92my", want: "<4:x><10:y>"},
		{name: "tabs expand to the tab width", in: "a\tb", want: "a   b"},
		{name: "backgrounds and other escapes are dropped", in: "\x1b[48;2;1;2;3m\x1b]8;;x\x07ok", want: "ok"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := text(ParseANSI([]byte(tc.in), 4)); got != tc.want {
				t.Fatalf("ParseANSI = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGet(t *testing.T) {
	root := t.TempDir()
	var long strings.Builder
	for i := 1; i <= 100; i++ {
		long.WriteString("line " + itoa(i) + "\n")
	}
	files := map[string]string{"a.go": "package a\n\nfunc A() {}\n", "long.txt": long.String(), "bin.dat": "x\x00y"}
	for p, b := range files {
		os.WriteFile(filepath.Join(root, p), []byte(b), 0o644)
	}
	os.Mkdir(filepath.Join(root, "dir"), 0o755)
	os.WriteFile(filepath.Join(root, "dir", "z"), nil, 0o644)
	cases := []struct {
		name     string
		item     picker.Item
		height   int
		wantKind string
		// want is the text of the window, and firstLine is the number of its
		// first line.
		want      string
		wantFirst int
	}{
		{name: "a file from the top", item: picker.Item{Kind: "file", Path: "a.go"}, height: 10, wantKind: "file", want: "package a\n\nfunc A() {}", wantFirst: 1},
		{name: "a match a third of the way down", item: picker.Item{Kind: "match", Path: "long.txt", Line: 50}, height: 9, wantKind: "file",
			want: "line 47\nline 48\nline 49\nline 50\nline 51\nline 52\nline 53\nline 54\nline 55", wantFirst: 47},
		{name: "near the end the window stays full", item: picker.Item{Kind: "match", Path: "long.txt", Line: 99}, height: 4, wantKind: "file",
			want: "line 97\nline 98\nline 99\nline 100", wantFirst: 97},
		{name: "a binary file", item: picker.Item{Kind: "file", Path: "bin.dat"}, height: 5, wantKind: "binary", want: "binary file, 3 bytes"},
		{name: "a directory", item: picker.Item{Kind: "file", Path: "dir"}, height: 5, wantKind: "dir", want: "z", wantFirst: 1},
		{name: "a missing file", item: picker.Item{Kind: "file", Path: "gone"}, height: 5, wantKind: "missing", want: "not found: " + filepath.Join(root, "gone")},
		{name: "an item's own preview text", item: picker.Item{Kind: "item", Text: "x", Preview: "one\ntwo"}, height: 5, wantKind: "text", want: "one\ntwo", wantFirst: 1},
	}
	p := New("") // plain text: bat is tested below
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pv := p.Get(Request{Item: tc.item, Root: root, Width: 80, Height: tc.height})
			if pv.Kind != tc.wantKind || text(pv.Lines) != tc.want || pv.First != tc.wantFirst {
				t.Fatalf("Get = kind %q first %d\n%s\nwant kind %q first %d\n%s", pv.Kind, pv.First, text(pv.Lines), tc.wantKind, tc.wantFirst, tc.want)
			}
		})
	}
}

func TestBatColours(t *testing.T) {
	bat, err := exec.LookPath("bat")
	if err != nil {
		t.Skip("bat not installed")
	}
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o644)
	p := New(bat)
	req := Request{Item: picker.Item{Kind: "file", Path: "a.go"}, Root: root, Width: 80, Height: 10}
	first := p.Get(req)
	if !first.Pending || text(first.Lines) != "package a\n\nfunc A() {}" {
		t.Fatalf("first Get: pending %v, text %q; want plain text, pending", first.Pending, text(first.Lines))
	}
	deadline := time.Now().Add(5 * time.Second)
	for !p.Cached(filepath.Join(root, "a.go")) {
		if time.Now().After(deadline) {
			t.Fatal("bat never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
	got := p.Get(req)
	if got.Pending || !strings.Contains(text(got.Lines), "<5:package>") {
		t.Fatalf("after bat: pending %v, text %q; want coloured", got.Pending, text(got.Lines))
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

// TestEmptyLinesAreLists checks that an empty line is encoded as [] and not
// null. The block is written in Lua, where a null in a list would end the list
// early.
func TestEmptyLinesAreLists(t *testing.T) {
	cases := []struct {
		name  string
		parse func([]byte) [][]picker.Span
	}{
		{name: "plain", parse: func(b []byte) [][]picker.Span { return plainLines(b, 4) }},
		{name: "ansi", parse: func(b []byte) [][]picker.Span { return ParseANSI(b, 4) }},
		{name: "clipped", parse: func(b []byte) [][]picker.Span {
			lines := plainLines(b, 4)
			for i, l := range lines {
				lines[i] = clip(l, 10)
			}
			return lines
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.parse([]byte("a\n\nb\n")))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := string(b), `[[{"t":"a"}],[],[{"t":"b"}]]`; got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		})
	}
}
