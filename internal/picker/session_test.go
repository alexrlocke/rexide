package picker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexrlocke/rexide/internal/index"
)

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for p, body := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func testDeps(t *testing.T) Deps {
	t.Helper()
	tool := index.FindTool("")
	rg := ""
	if tool.Name == "rg" {
		rg = tool.Argv[0]
	}
	return Deps{Index: index.NewManager(tool), Tools: Tools{Rg: rg}}
}

// settle repeats a query until the list is complete and ranked. It returns the
// page and the text of each row.
func settle(t *testing.T, s *Session, q string) (*Page, []string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		p, err := s.Query(context.Background(), q, 0, 50, 80)
		if err != nil {
			t.Fatal(err)
		}
		if (!p.Loading && !p.Partial) || time.Now().After(deadline) {
			var rows []string
			for _, r := range p.Rows {
				var b strings.Builder
				for _, sp := range r.Spans {
					b.WriteString(sp.Text)
				}
				rows = append(rows, b.String())
			}
			return p, rows
		}
		time.Sleep(5 * time.Millisecond)
	}
}

var tree = map[string]string{
	"main.go":          "package main\n\nfunc main() { hello() }\n",
	"lib/hello.go":     "package lib\n\n// TODO: say more\nfunc hello() {}\n",
	".config/x.toml":   "hello = 1\n",
	"docs/My Notes.md": "hello notes\n",
}

func TestSources(t *testing.T) {
	deps := testDeps(t)
	cases := []struct {
		name string
		spec Spec
		// toggle is the toggle to flip before the query.
		toggle string
		query  string
		want   string
		needRg bool
	}{
		{name: "files leave out dot folders", spec: Spec{Source: "files"}, want: "docs/My Notes.md,lib/hello.go,main.go"},
		{name: "files with hidden", spec: Spec{Source: "files"}, toggle: "hidden", want: ".config/x.toml,docs/My Notes.md,lib/hello.go,main.go"},
		{name: "files ranked for a query", spec: Spec{Source: "files"}, query: "hel", want: "lib/hello.go"},
		{name: "live grep lists rg's matches", spec: Spec{Source: "grep"}, query: "hello", needRg: true,
			want: "docs/My Notes.md:1:1 hello notes,lib/hello.go:4:6 func hello() {},main.go:3:15 func main() { hello() }"},
		{name: "grep with a fixed pattern, filtered by the query", spec: Spec{Source: "grep", Search: "TODO"}, needRg: true,
			want: "lib/hello.go:3:4 // TODO: say more"},
		{name: "a command's lines as files", spec: Spec{Source: "cmd", Cmd: []string{"printf", "a.go\\nb/c.go\\n"}, As: "file"}, query: "c", want: "b/c.go"},
		{name: "jsonl items", spec: Spec{Source: "jsonl", Cmd: []string{"printf", `{"text":"one","data":1}\n{"path":"main.go","line":3}\n`}}, want: "main.go:3,one"},
		{name: "given items", spec: Spec{Source: "items", Items: []Item{{Text: "Apple"}, {Text: "Banana"}}}, query: "ban", want: "Banana"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.needRg && deps.Tools.Rg == "" {
				t.Skip("rg not installed")
			}
			root := writeTree(t, tree)
			// rg reads .gitignore only inside a git work tree, so nothing is
			// ignored here.
			tc.spec.Root = root
			s, err := NewSession("t", tc.spec, deps)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if tc.toggle != "" {
				if _, err := s.Toggle(tc.toggle); err != nil {
					t.Fatal(err)
				}
			}
			p, rows := settle(t, s, tc.query)
			if tc.query == "" || tc.spec.Source == "grep" {
				// The input order is not guaranteed, because rg runs in
				// parallel.
				rows = sorted(rows)
			}
			if got := strings.Join(rows, ","); got != tc.want {
				t.Fatalf("rows = %q, want %q (note %q)", got, tc.want, p.Note)
			}
		})
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestSelection(t *testing.T) {
	s, err := NewSession("t", Spec{Source: "items", Items: []Item{{Text: "a"}, {Text: "b"}, {Text: "c"}}}, testDeps(t))
	if err != nil {
		t.Fatal(err)
	}
	texts := func(items []Item) string {
		var out []string
		for _, it := range items {
			out = append(out, it.Text)
		}
		return strings.Join(out, ",")
	}
	settle(t, s, "")
	cases := []struct {
		name string
		do   func()
		pos  int
		want string
	}{
		{name: "no selection: the item under the cursor", do: func() {}, pos: 1, want: "b"},
		{name: "selected items, in the order picked", do: func() { s.Select("toggle", 2); s.Select("toggle", 0) }, want: "c,a"},
		{name: "toggling again unselects", do: func() { s.Select("toggle", 2) }, want: "a"},
		{name: "select all", do: func() { s.Select("all", 0) }, want: "a,b,c"},
		{name: "select all again clears", do: func() { s.Select("all", 0) }, pos: 2, want: "c"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.do()
			if got := texts(s.Chosen(tc.pos)); got != tc.want {
				t.Fatalf("chosen = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGitStatus(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := writeTree(t, map[string]string{"a.go": "a\n", "sub/b.go": "b\n"})
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", "a.go")
	git("commit", "-qm", "a")
	os.WriteFile(filepath.Join(root, "a.go"), []byte("changed\n"), 0o644)
	s, err := NewSession("t", Spec{Source: "git_status", Root: filepath.Join(root, "sub")}, testDeps(t))
	if err != nil {
		t.Fatal(err)
	}
	_, rows := settle(t, s, "")
	// Paths are relative to the picker's root, which is a subdirectory here.
	if got, want := strings.Join(sorted(rows), ","), "?? b.go,·M ../a.go"; strings.ReplaceAll(got, "??", "??") != want {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}

// TestAwait checks that a query after Await sees the finished list. This is
// what lets the first frame after a key press show results.
func TestAwait(t *testing.T) {
	deps := testDeps(t)
	cases := []struct {
		name   string
		spec   Spec
		query  string
		needRg bool
	}{
		{name: "files", spec: Spec{Source: "files"}, query: "hel"},
		{name: "live grep runs rg for the query", spec: Spec{Source: "grep"}, query: "hello", needRg: true},
		{name: "a command", spec: Spec{Source: "cmd", Cmd: []string{"printf", "a\\nb\\n"}}, query: "a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.needRg && deps.Tools.Rg == "" {
				t.Skip("rg not installed")
			}
			tc.spec.Root = writeTree(t, tree)
			s, err := NewSession("t", tc.spec, deps)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.Await(t.Context(), tc.query, 5*time.Second)
			p, err := s.Query(t.Context(), tc.query, 0, 10, 80)
			if err != nil {
				t.Fatal(err)
			}
			if p.Loading || p.Matched == 0 {
				t.Fatalf("after Await: loading %v, matched %d; want a finished list with matches", p.Loading, p.Matched)
			}
		})
	}
}
