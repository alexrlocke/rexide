package index

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func writeFiles(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, n := range names {
		p := filepath.Join(root, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func list(t *testing.T, ix *Index) string {
	t.Helper()
	if err := ix.Err(); err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := 0; i < ix.Items.Len(); i++ {
		out = append(out, ix.Items.Text(i))
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func TestTools(t *testing.T) {
	find := Tool{Name: "find", Argv: []string{"find", ".", "-type", "f", "-not", "-path", "*/.git/*"}, Strip: "./"}
	rg := func(t *testing.T) Tool {
		tool := FindTool("")
		if tool.Name != "rg" {
			t.Skip("rg not installed")
		}
		return tool
	}
	cases := []struct {
		name  string
		tool  func(t *testing.T) Tool
		flags Flags
		want  string
	}{
		{name: "find leaves out dot files", tool: func(*testing.T) Tool { return find }, want: "a/b.go,ignored.log,top.txt"},
		{name: "find with hidden", tool: func(*testing.T) Tool { return find }, flags: Flags{Hidden: true}, want: ".gitignore,.hidden,a/b.go,ignored.log,top.txt"},
		{name: "rg respects .gitignore", tool: rg, want: "a/b.go,top.txt"},
		{name: "rg with hidden", tool: rg, flags: Flags{Hidden: true}, want: ".gitignore,.hidden,a/b.go,top.txt"},
		{name: "rg with ignored", tool: rg, flags: Flags{Ignored: true}, want: "a/b.go,ignored.log,top.txt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFiles(t, root, "top.txt", "a/b.go", ".hidden", "ignored.log", ".git/HEAD")
			if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.log\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			m := NewManager(tc.tool(t))
			ix := m.Get(root, tc.flags)
			<-ix.Done()
			if got := list(t, ix); got != tc.want {
				t.Fatalf("listed %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRefresh(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, "one")
	m := NewManager(Tool{Name: "find", Argv: []string{"find", ".", "-type", "f"}, Strip: "./"})
	m.MaxAge = time.Millisecond
	ix := m.Get(root, Flags{})
	<-ix.Done()
	if got := list(t, ix); got != "one" {
		t.Fatalf("first list %q", got)
	}
	writeFiles(t, root, "two")
	time.Sleep(5 * time.Millisecond)
	// A stale index is served while a new one is made.
	if again := m.Get(root, Flags{}); again != ix {
		t.Fatal("Get didn't serve the stale index")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		fresh := m.Get(root, Flags{})
		if fresh != ix {
			<-fresh.Done()
			if got := list(t, fresh); got != "one,two" {
				t.Fatalf("fresh list %q", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("never refreshed")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestMissingRoot(t *testing.T) {
	m := NewManager(Tool{Name: "find", Argv: []string{"find", ".", "-type", "f"}})
	ix := m.Get(filepath.Join(t.TempDir(), "gone"), Flags{})
	<-ix.Done()
	if ix.Err() == nil {
		t.Fatal("no error for a missing root")
	}
}
