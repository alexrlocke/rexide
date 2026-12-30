package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alexrlocke/rexide/internal/preview"
	"github.com/alexrlocke/rexide/internal/proto"
)

// sockDir returns a temporary directory for a socket. It does not use
// t.TempDir, which includes the name of the test and can exceed the limit of
// 104 bytes that macOS sets for a socket path.
func sockDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rxt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// testServer starts a server in a temporary directory. It returns the server
// and a connection to it.
func testServer(t *testing.T, opts Options) (*Server, *proto.Conn) {
	t.Helper()
	if opts.Dir == "" {
		opts.Dir = sockDir(t)
	}
	if opts.StateDir == "" {
		opts.StateDir = t.TempDir()
	}
	if opts.Idle == 0 {
		opts.Idle = -1
	}
	s := New(opts)
	if err := s.Listen(false); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Serve(); close(done) }()
	t.Cleanup(func() { s.Stop(); <-done })
	return s, dial(t, opts.Dir)
}

func dial(t *testing.T, dir string) *proto.Conn {
	t.Helper()
	nc, err := net.Dial("unix", SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	c := proto.NewConn(nc, nc, nc)
	go c.Serve(context.Background())
	t.Cleanup(func() { c.Close() })
	return c
}

func call[T any](t *testing.T, c *proto.Conn, method string, params any) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out T
	if err := c.Call(ctx, method, params, &out); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return out
}

type page struct {
	Matched int  `json:"matched"`
	Loading bool `json:"loading"`
	Partial bool `json:"partial"`
	Rows    []struct {
		Spans []struct {
			T string `json:"t"`
		} `json:"s"`
	} `json:"rows"`
}

func (p page) texts() []string {
	var out []string
	for _, r := range p.Rows {
		var b strings.Builder
		for _, s := range r.Spans {
			b.WriteString(s.T)
		}
		out = append(out, b.String())
	}
	return out
}

// settle repeats a query until its result is complete.
func settle(t *testing.T, c *proto.Conn, id, q string) page {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		p := call[page](t, c, "picker.query", map[string]any{"id": id, "query": q, "limit": 20, "width": 60})
		if (!p.Loading && !p.Partial) || time.Now().After(deadline) {
			return p
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for p, b := range files {
		os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755)
		if err := os.WriteFile(filepath.Join(root, p), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestPickerFlow(t *testing.T) {
	root := writeFiles(t, map[string]string{"cmd/main.go": "package main\n", "lib/util.go": "package lib\n", "README.md": "# hi\n"})
	_, c := testServer(t, Options{})

	hello := call[map[string]any](t, c, "hello", nil)
	if hello["version"] != Version {
		t.Fatalf("hello version = %v, want %v", hello["version"], Version)
	}

	open := call[struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Root  string `json:"root"`
	}](t, c, "picker.open", map[string]any{"spec": map[string]any{"source": "files", "name": "files"}, "origin": map[string]any{"cwd": root}})
	if open.Title != "Files" || open.Root != root {
		t.Fatalf("open = %+v; want title Files, root the origin's cwd", open)
	}

	steps := []struct {
		name  string
		query string
		want  string
	}{
		{name: "everything", query: "", want: "3 rows"},
		{name: "a query ranks", query: "util", want: "lib/util.go"},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			p := settle(t, c, open.ID, st.query)
			got := strings.Join(p.texts(), ",")
			if st.want == "3 rows" {
				if len(p.Rows) != 3 {
					t.Fatalf("rows = %q, want 3", got)
				}
				return
			}
			if got != st.want {
				t.Fatalf("rows = %q, want %q", got, st.want)
			}
		})
	}

	t.Run("preview of the first match", func(t *testing.T) {
		pv := call[struct {
			Title string `json:"title"`
			Lines [][]struct {
				T string `json:"t"`
			} `json:"lines"`
		}](t, c, "picker.preview", map[string]any{"id": open.ID, "pos": 0, "width": 40, "height": 5})
		if pv.Title != "lib/util.go" || len(pv.Lines) != 1 || pv.Lines[0][0].T != "package lib" {
			t.Fatalf("preview = %+v", pv)
		}
	})

	t.Run("preview of a file outside any picker", func(t *testing.T) {
		path := filepath.Join(root, "lib/util.go")
		cases := []struct {
			name      string
			params    map[string]any
			wantTitle string
			wantKind  string
			wantFocus int
			wantText  string
		}{
			{name: "an absolute path", params: map[string]any{"path": path, "line": 1}, wantTitle: path, wantKind: "file", wantFocus: 1, wantText: "package lib"},
			{name: "a relative path", params: map[string]any{"path": "lib/util.go", "directory": root}, wantTitle: "lib/util.go", wantKind: "file", wantText: "package lib"},
			{name: "text", params: map[string]any{"text": "hello", "title": "Note"}, wantTitle: "Note", wantKind: "text", wantText: "hello"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tc.params["width"], tc.params["height"] = 40, 5
				pv := call[preview.Preview](t, c, "preview.get", tc.params)
				if pv.Title != tc.wantTitle || pv.Kind != tc.wantKind || pv.Focus != tc.wantFocus || len(pv.Lines) != 1 || pv.Lines[0][0].Text != tc.wantText {
					t.Fatalf("preview = %+v", pv)
				}
			})
		}
		for name, params := range map[string]map[string]any{"no path or text": {}, "a relative path without a directory": {"path": "lib/util.go"}} {
			if err := c.Call(context.Background(), "preview.get", params, nil); err == nil {
				t.Fatalf("%s: want an error", name)
			}
		}
	})

	var chosen struct {
		Items []struct {
			Path string `json:"path"`
			Abs  string `json:"abspath"`
		} `json:"items"`
	}
	t.Run("chosen has the absolute path", func(t *testing.T) {
		chosen = call[struct {
			Items []struct {
				Path string `json:"path"`
				Abs  string `json:"abspath"`
			} `json:"items"`
		}](t, c, "picker.chosen", map[string]any{"id": open.ID, "pos": 0})
		if len(chosen.Items) != 1 || chosen.Items[0].Abs != filepath.Join(root, "lib/util.go") {
			t.Fatalf("chosen = %+v", chosen)
		}
	})

	t.Run("closing records the visit and the resume state", func(t *testing.T) {
		call[map[string]any](t, c, "picker.close", map[string]any{
			"id": open.ID, "query": "util", "cursor": 0,
			"result": map[string]any{"items": []any{map[string]any{"path": "lib/util.go", "kind": "file", "text": "lib/util.go"}}, "action": "confirm"},
		})
		recent := call[struct {
			Paths []string `json:"paths"`
		}](t, c, "recent.list", nil)
		if len(recent.Paths) != 1 || recent.Paths[0] != filepath.Join(root, "lib/util.go") {
			t.Fatalf("recent = %v", recent.Paths)
		}
		res := call[struct {
			Query string `json:"query"`
		}](t, c, "picker.resume", map[string]any{"name": "files"})
		if res.Query != "util" {
			t.Fatalf("resume query = %q, want util", res.Query)
		}
	})

	t.Run("a closed picker is gone", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err := c.Call(ctx, "picker.query", map[string]any{"id": open.ID}, nil)
		if pe, ok := err.(*proto.Error); !ok || pe.Code != proto.CodeNotFound {
			t.Fatalf("query after close: %v, want not_found", err)
		}
	})
}

// TestRoute checks which receiver takes a pick. A receiver registered for the
// block comes before one that is running in the block's terminal.
func TestRoute(t *testing.T) {
	all := []*Receiver{
		{Kind: "nvim", PIDs: []int{101, 100}, Blocks: []string{"b1"}, Verbs: []string{"edit", "split"}, Kinds: []string{"file", "match"}, seq: 1},
		{Kind: "neorex", Blocks: []string{"b2", "b3"}, seq: 2},
		{Kind: "vim", PIDs: []int{200}, seq: 3},
		{Kind: "newer", Blocks: []string{"b3"}, seq: 4},
	}
	cases := []struct {
		name       string
		block      string
		pids       []int
		verb, kind string
		want       string // the receiver's kind, or "" for none
	}{
		{name: "by block, its pid in the terminal", block: "b1", pids: []int{100}, want: "nvim"},
		// Neovim's terminal UI runs in the terminal, and its server runs under
		// the UI.
		{name: "by block, its TUI's pid in the terminal", block: "b1", pids: []int{101}, want: "nvim"},
		{name: "by block, no terminal to check", block: "b1", want: "nvim"},
		{name: "by block, no pid registered", block: "b2", pids: []int{555}, want: "neorex"},
		{name: "a suspended editor doesn't take its shell's pick", block: "b1", pids: []int{99}, want: ""},
		{name: "by pid, the block unknown to it", block: "bx", pids: []int{1, 200}, want: "vim"},
		{name: "by pid, with no block", pids: []int{100}, want: "nvim"},
		{name: "the newer registration wins a block", block: "b3", want: "newer"},
		{name: "a verb it doesn't take", block: "b1", pids: []int{100}, verb: "qflist", want: ""},
		{name: "a verb it takes", block: "b1", pids: []int{100}, verb: "split", want: "nvim"},
		{name: "a kind it doesn't take", block: "b1", kind: "item", want: ""},
		{name: "none registered there", block: "b9", pids: []int{7}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if r := route(all, tc.block, tc.pids, tc.verb, tc.kind); r != nil {
				got = r.Kind
			}
			if got != tc.want {
				t.Fatalf("route(%q, %v, %q, %q) = %q, want %q", tc.block, tc.pids, tc.verb, tc.kind, got, tc.want)
			}
		})
	}
}

// fakeReceiver registers on its own connection, as an editor plugin does. Each
// call that the server makes to it is sent on the returned channel, as the
// method and its parameters. It answers source.list with list. If hang is
// true, it never answers receiver.deliver.
func fakeReceiver(t *testing.T, dir string, reg, list map[string]any, hang bool) (*proto.Conn, chan string) {
	t.Helper()
	c := dial(t, dir)
	got := make(chan string, 8)
	c.Handle = func(method string) proto.Handler {
		return func(ctx context.Context, _ *proto.Conn, raw json.RawMessage) (any, error) {
			got <- method + " " + string(raw)
			if method == "receiver.deliver" && hang {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			if method == "source.list" {
				return list, nil
			}
			return map[string]any{}, nil
		}
	}
	call[map[string]any](t, c, "receiver.register", reg)
	return c, got
}

// next returns the receiver's next call. It fails the test if none arrives in
// time.
func next(t *testing.T, got chan string) string {
	t.Helper()
	select {
	case s := <-got:
		return s
	case <-time.After(2 * time.Second):
		t.Fatal("the receiver was never called")
		return ""
	}
}

func TestReceiverSources(t *testing.T) {
	root := writeFiles(t, map[string]string{"a.go": "a\n", "b/c.go": "c\n"})
	dir := sockDir(t)
	_, c := testServer(t, Options{Dir: dir})
	_, got := fakeReceiver(t, dir,
		map[string]any{"kind": "nvim", "name": "Neovim", "pids": []int{4242}, "cwd": root, "blocks": []string{"block:ed"}, "sources": []string{"buffers"}},
		map[string]any{"items": []any{
			map[string]any{"path": filepath.Join(root, "a.go"), "current": true},
			map[string]any{"path": filepath.Join(root, "b/c.go"), "modified": true, "line": 3},
		}}, false)

	cases := []struct {
		name     string
		origin   map[string]any
		rows     string
		receiver string // the footer's name for who takes Enter
		note     bool
	}{
		{name: "buffers from the receiver over the origin", origin: map[string]any{"block": "block:ed", "cwd": root, "pids": []int{1, 4242}},
			rows: "a.go  current,b/c.go  modified", receiver: "Neovim"},
		{name: "by pid, the block unknown", origin: map[string]any{"cwd": root, "pids": []int{4242}},
			rows: "a.go  current,b/c.go  modified", receiver: "Neovim"},
		{name: "no receiver: a note, no rows", origin: map[string]any{"cwd": root, "pids": []int{7}}, note: true},
		// Lua sends an empty list as {}, as for a block whose program has
		// exited.
		{name: "pids as Lua's empty table", origin: map[string]any{"block": "block:ed", "cwd": root, "pids": map[string]any{}},
			rows: "a.go  current,b/c.go  modified", receiver: "Neovim"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			open := call[struct {
				ID       string `json:"id"`
				Note     string `json:"note"`
				Receiver struct {
					Name string `json:"name"`
				} `json:"receiver"`
			}](t, c, "picker.open", map[string]any{"spec": map[string]any{"source": "buffers", "name": "buffers"}, "origin": tc.origin})
			if tc.note {
				if open.Note == "" || open.Receiver.Name != "" {
					t.Fatalf("open = %+v, want a note and no receiver", open)
				}
				return
			}
			if l := next(t, got); !strings.HasPrefix(l, "source.list ") || !strings.Contains(l, `"name":"buffers"`) {
				t.Fatalf("the receiver got %s, want source.list of buffers", l)
			}
			if rows := strings.Join(settle(t, c, open.ID, "").texts(), ","); rows != tc.rows {
				t.Fatalf("rows = %q, want %q", rows, tc.rows)
			}
			if open.Receiver.Name != tc.receiver {
				t.Fatalf("open's receiver = %q, want %q", open.Receiver.Name, tc.receiver)
			}
		})
	}
}

func TestReceiverDeliver(t *testing.T) {
	dir := sockDir(t)
	_, c := testServer(t, Options{Dir: dir})
	_, got := fakeReceiver(t, dir, map[string]any{
		"kind": "nvim", "name": "Neovim", "pids": []int{4242}, "blocks": []string{"block:ed"},
		"verbs": []string{"edit", "vsplit", "qflist"}, "kinds": []string{"file", "match"},
	}, nil, false)

	cases := []struct {
		name   string
		params map[string]any
		// want holds parts of the call that the receiver should get. If empty,
		// the receiver should not be called.
		want []string
	}{
		{name: "to the block's receiver, with the block",
			params: map[string]any{"block": "block:ed", "pids": []int{4242}, "verb": "vsplit", "kind": "file", "items": []any{map[string]any{"abspath": "/x"}}, "root": "/r"},
			want:   []string{`"verb":"vsplit"`, `"block":"block:ed"`, `"/x"`, `"root":"/r"`}},
		{name: "by pid", params: map[string]any{"pids": []int{4242}, "verb": "edit", "items": []any{}}, want: []string{`"verb":"edit"`}},
		{name: "a verb it didn't register", params: map[string]any{"block": "block:ed", "verb": "tab", "items": []any{}}},
		{name: "a kind it didn't register", params: map[string]any{"block": "block:ed", "verb": "edit", "kind": "item", "items": []any{}}},
		{name: "another block", params: map[string]any{"block": "block:else", "pids": []int{1}, "verb": "edit", "items": []any{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := call[struct {
				Delivered bool   `json:"delivered"`
				Name      string `json:"name"`
			}](t, c, "receiver.deliver", tc.params)
			if res.Delivered != (tc.want != nil) {
				t.Fatalf("delivered = %v, want %v", res.Delivered, tc.want != nil)
			}
			if tc.want == nil {
				select {
				case l := <-got:
					t.Fatalf("the receiver got %s, want nothing", l)
				default:
				}
				return
			}
			if res.Name != "Neovim" {
				t.Fatalf("delivered by %q, want Neovim", res.Name)
			}
			l := next(t, got)
			for _, w := range tc.want {
				if !strings.Contains(l, w) {
					t.Fatalf("the receiver got %s, want %s in it", l, w)
				}
			}
		})
	}

	t.Run("a deliver needs a verb", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err := c.Call(ctx, "receiver.deliver", map[string]any{"block": "block:ed"}, nil)
		if pe, ok := err.(*proto.Error); !ok || pe.Code != proto.CodeBadParams {
			t.Fatalf("deliver with no verb: %v, want bad_params", err)
		}
	})
}

// TestRootFromReceiver checks which directory a picker searches. The root in
// the spec comes first, then the working directory of the app registered for
// the block, then that of the block.
func TestRootFromReceiver(t *testing.T) {
	dir := sockDir(t)
	_, c := testServer(t, Options{Dir: dir})
	editor, block := t.TempDir(), t.TempDir()
	fakeReceiver(t, dir, map[string]any{"kind": "neorex", "cwd": editor, "blocks": []string{"block:ed"}}, nil, false)
	cases := []struct {
		name   string
		spec   map[string]any
		origin map[string]any
		want   string
	}{
		{name: "the receiver's cwd, not its helper's", spec: map[string]any{"source": "files"}, origin: map[string]any{"block": "block:ed", "cwd": block}, want: editor},
		{name: "no receiver: the block's cwd", spec: map[string]any{"source": "files"}, origin: map[string]any{"block": "block:other", "cwd": block}, want: block},
		{name: "the spec's root wins", spec: map[string]any{"source": "files", "root": block}, origin: map[string]any{"block": "block:ed", "cwd": "/"}, want: block},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			open := call[struct {
				Root string `json:"root"`
			}](t, c, "picker.open", map[string]any{"spec": tc.spec, "origin": tc.origin})
			if open.Root != tc.want {
				t.Fatalf("root = %q, want %q", open.Root, tc.want)
			}
		})
	}
}

// TestReceiverRegisterOrder checks that when an app registers several times in a
// row, the server keeps the last registration.
func TestReceiverRegisterOrder(t *testing.T) {
	_, c := testServer(t, Options{})
	for range 200 {
		for _, blocks := range [][]string{{"block:old"}, {"block:older"}, {}} {
			if err := c.Notify("receiver.register", map[string]any{"kind": "neorex", "blocks": blocks}); err != nil {
				t.Fatal(err)
			}
		}
		for _, block := range []string{"block:old", "block:older"} {
			if r := call[map[string]any](t, c, "receiver.find", map[string]any{"block": block}); r != nil {
				t.Fatalf("%s is still registered: %v", block, r)
			}
		}
	}
}

// TestReceiverLifecycle checks what happens when a receiver registers again
// and when it disconnects.
func TestReceiverLifecycle(t *testing.T) {
	dir := sockDir(t)
	_, c := testServer(t, Options{Dir: dir})
	ed, got := fakeReceiver(t, dir, map[string]any{"kind": "neorex", "blocks": []string{"block:a"}}, nil, false)
	delivered := func(block string) bool {
		t.Helper()
		return call[struct {
			Delivered bool `json:"delivered"`
		}](t, c, "receiver.deliver", map[string]any{"block": block, "verb": "edit", "items": []any{}}).Delivered
	}

	if !delivered("block:a") {
		t.Fatal("not delivered to its block")
	}
	next(t, got)
	// neorex registers again whenever its panes change.
	call[map[string]any](t, ed, "receiver.register", map[string]any{"kind": "neorex", "blocks": []string{"block:b"}})
	if delivered("block:a") {
		t.Fatal("delivered to a block it gave up")
	}
	if !delivered("block:b") {
		t.Fatal("not delivered to its new block")
	}
	next(t, got)
	// A delivery just after a disconnect may still find the receiver. This
	// must not be an error.
	ed.Close()
	deadline := time.Now().Add(2 * time.Second)
	for delivered("block:b") {
		next(t, got)
		if time.Now().After(deadline) {
			t.Fatal("still delivering to a receiver that hung up")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestDeliverToGone delivers to a receiver whose connection has closed before
// the server noticed. Nothing is delivered, there is no error, and the
// receiver is removed.
func TestDeliverToGone(t *testing.T) {
	dir := sockDir(t)
	s, c := testServer(t, Options{Dir: dir})
	ed, _ := fakeReceiver(t, dir, map[string]any{"kind": "nvim", "blocks": []string{"block:a"}}, nil, false)
	// Close the server's end of the receiver's connection without telling the
	// server.
	var r *Receiver
	s.mu.Lock()
	for _, x := range s.receivers {
		r = x
	}
	s.mu.Unlock()
	r.conn.Close()
	res := call[struct {
		Delivered bool `json:"delivered"`
	}](t, c, "receiver.deliver", map[string]any{"block": "block:a", "verb": "edit", "items": []any{}})
	if res.Delivered {
		t.Fatal("delivered to a closed connection")
	}
	if got := s.findReceiver("block:a", nil, "", ""); got != nil {
		t.Fatalf("still registered: %+v", got)
	}
	ed.Close()
}

// TestReceiverList checks that receiver.list returns the receivers in the given
// blocks, except the one under the picker.
func TestReceiverList(t *testing.T) {
	dir := sockDir(t)
	_, c := testServer(t, Options{Dir: dir})
	fakeReceiver(t, dir, map[string]any{"kind": "nvim", "name": "one", "pids": []int{101}, "blocks": []string{"block:1"}, "cwd": "/a", "file": "/a/x.go"}, nil, false)
	fakeReceiver(t, dir, map[string]any{"kind": "neorex", "name": "two", "blocks": []string{"block:2", "block:3"}}, nil, false)
	fakeReceiver(t, dir, map[string]any{"kind": "nvim", "name": "elsewhere", "blocks": []string{"block:9"}}, nil, false)
	session := []string{"block:0", "block:1", "block:2", "block:3"}
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{name: "over another app: each editor once, however many panes", params: map[string]any{"blocks": session, "block": "block:0", "pids": []int{7}}, want: "one,two"},
		{name: "over a pane of one", params: map[string]any{"blocks": session, "block": "block:3", "pids": []int{7}}, want: "one"},
		{name: "over the shell of a suspended one", params: map[string]any{"blocks": session, "block": "block:1", "pids": []int{7}}, want: "one,two"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := call[struct {
				Receivers []Receiver `json:"receivers"`
			}](t, c, "receiver.list", tc.params)
			var names []string
			for _, r := range res.Receivers {
				if r.ID == "" {
					t.Fatalf("%s has no ID", r.Name)
				}
				names = append(names, r.Name)
			}
			if got := strings.Join(names, ","); got != tc.want {
				t.Fatalf("listed %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDeliverByID sends items to a receiver that is not under the picker.
func TestDeliverByID(t *testing.T) {
	dir := sockDir(t)
	_, c := testServer(t, Options{Dir: dir})
	reg := map[string]any{"kind": "neorex", "name": "neorex", "blocks": []string{"block:a"}, "kinds": []string{"file"}}
	ed, got := fakeReceiver(t, dir, reg, nil, false)
	list := func() Receiver {
		t.Helper()
		rs := call[struct {
			Receivers []Receiver `json:"receivers"`
		}](t, c, "receiver.list", map[string]any{"blocks": []string{"block:a", "block:b"}}).Receivers
		if len(rs) != 1 {
			t.Fatalf("%d receivers, want 1", len(rs))
		}
		return rs[0]
	}
	id := list().ID
	// The ID stays the same when the app registers again.
	reg["blocks"] = []string{"block:b"}
	call[map[string]any](t, ed, "receiver.register", reg)
	if again := list().ID; again != id {
		t.Fatalf("the ID changed from %q to %q", id, again)
	}

	res := call[struct {
		Delivered bool   `json:"delivered"`
		Block     string `json:"block"`
	}](t, c, "receiver.deliver", map[string]any{"id": id, "verb": "edit", "kind": "file", "items": []any{}})
	// The receiver didn't say where the items opened, so it is one of its
	// blocks.
	if !res.Delivered || res.Block != "block:b" {
		t.Fatalf("deliver = %+v, want it delivered in block:b", res)
	}
	if l := next(t, got); !strings.Contains(l, `"locate":true`) || !strings.Contains(l, `"block":""`) {
		t.Fatalf("the receiver got %s, want locate and no block", l)
	}
	if res := call[map[string]any](t, c, "receiver.deliver", map[string]any{"id": "r0-0", "verb": "edit", "items": []any{}}); res["delivered"] != false {
		t.Fatalf("deliver to an unknown ID = %v", res)
	}
}

// TestDeliverToStopped delivers to an app that has stopped reading its
// connection. The call must end, even if the items fill the socket's buffer.
func TestDeliverToStopped(t *testing.T) {
	dir := sockDir(t)
	s, c := testServer(t, Options{Dir: dir, receiverTimeout: 100 * time.Millisecond})
	nc, err := net.Dial("unix", SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	nc.Write([]byte(`{"v":1,"id":1,"method":"receiver.register","params":{"kind":"nvim","name":"Neovim","blocks":["block:z"]}}` + "\n"))
	bufio.NewReader(nc).ReadString('\n')
	id := s.findReceiver("block:z", nil, "", "").ID
	items := []string{strings.Repeat("x", 1<<20)}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err = c.Call(ctx, "receiver.deliver", map[string]any{"id": id, "verb": "edit", "items": items}, nil)
	if pe, ok := err.(*proto.Error); !ok || pe.Message != "Neovim isn't responding" {
		t.Fatalf("deliver = %v, want Neovim isn't responding", err)
	}
}

func TestReceiverErrors(t *testing.T) {
	cases := []struct {
		name   string
		method string
		params map[string]any
		code   string
	}{
		{name: "a receiver needs a kind", method: "receiver.register", params: map[string]any{"blocks": []string{"b"}}, code: proto.CodeBadParams},
		{name: "one that never answers is unavailable, soon", method: "receiver.deliver", params: map[string]any{"block": "block:hung", "verb": "edit", "items": []any{}}, code: proto.CodeUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := sockDir(t)
			_, c := testServer(t, Options{Dir: dir, receiverTimeout: 50 * time.Millisecond})
			fakeReceiver(t, dir, map[string]any{"kind": "x", "blocks": []string{"block:hung"}}, nil, true)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err := c.Call(ctx, tc.method, tc.params, nil)
			if pe, ok := err.(*proto.Error); !ok || pe.Code != tc.code {
				t.Fatalf("%s: %v, want %s", tc.method, err, tc.code)
			}
		})
	}
}

func TestRuntimeDir(t *testing.T) {
	cases := []struct {
		name, rexide, xdg, want string
	}{
		{name: "REXIDE_DIR wins", rexide: "/r", xdg: "/x", want: "/r"},
		{name: "then XDG_RUNTIME_DIR", xdg: "/run/user/5", want: "/run/user/5/rexide"},
		// $TMPDIR is not used, because it is too long for a socket path on
		// macOS.
		{name: "else /tmp", want: "/tmp/rexide-" + strconv.Itoa(os.Getuid())},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("REXIDE_DIR", tc.rexide)
			t.Setenv("XDG_RUNTIME_DIR", tc.xdg)
			t.Setenv("TMPDIR", "/var/folders/xx/a-long-per-user-temporary-directory/T/")
			if got := RuntimeDir(); got != tc.want {
				t.Fatalf("RuntimeDir() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestChannel uses the protocol over a pair of FIFOs in the same way as a Lua
// block: it writes a line, then reads a line.
func TestChannel(t *testing.T) {
	dir := sockDir(t)
	_, c := testServer(t, Options{Dir: dir})
	ch := call[struct {
		Req     string `json:"req"`
		Rsp     string `json:"rsp"`
		Version string `json:"version"`
	}](t, c, "channel.open", map[string]any{"name": "block"})
	if ch.Version != Version {
		t.Fatalf("channel version %q, want %q", ch.Version, Version)
	}
	w, err := os.OpenFile(ch.Req, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	r, err := os.Open(ch.Rsp)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rd := bufio.NewReader(r)
	for i, method := range []string{"hello", "nope"} {
		w.Write([]byte(`{"v":1,"id":` + string(rune('1'+i)) + `,"method":"` + method + `","params":{}}` + "\n"))
		line, err := rd.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		var m proto.Message
		json.Unmarshal([]byte(line), &m)
		if method == "hello" && (m.Error != nil || !strings.Contains(string(m.Result), Version)) {
			t.Fatalf("hello over the channel: %s", line)
		}
		if method == "nope" && (m.Error == nil || m.Error.Code != proto.CodeUnknownMethod) {
			t.Fatalf("unknown method over the channel: %s", line)
		}
	}
}

func TestLifecycle(t *testing.T) {
	t.Run("a second server won't take a live socket", func(t *testing.T) {
		dir := sockDir(t)
		testServer(t, Options{Dir: dir})
		if err := New(Options{Dir: dir}).Listen(false); err != ErrRunning {
			t.Fatalf("Listen = %v, want ErrRunning", err)
		}
	})
	t.Run("replace stops the old server", func(t *testing.T) {
		dir := sockDir(t)
		old := New(Options{Dir: dir, Idle: -1})
		if err := old.Listen(false); err != nil {
			t.Fatal(err)
		}
		oldDone := make(chan struct{})
		go func() { old.Serve(); close(oldDone) }()
		s := New(Options{Dir: dir, Idle: -1})
		if err := s.Listen(true); err != nil {
			t.Fatal(err)
		}
		go s.Serve()
		defer s.Stop()
		select {
		case <-oldDone:
		case <-time.After(2 * time.Second):
			t.Fatal("the old server kept running")
		}
		call[map[string]any](t, dial(t, dir), "hello", nil)
	})
	t.Run("idle exit", func(t *testing.T) {
		dir := sockDir(t)
		s := New(Options{Dir: dir, Idle: 80 * time.Millisecond})
		if err := s.Listen(false); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { s.Serve(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			s.Stop()
			t.Fatal("the server never exited")
		}
		if _, err := os.Stat(SocketPath(dir)); !os.IsNotExist(err) {
			t.Fatalf("socket left behind: %v", err)
		}
	})
}

// TestStageAndWait follows the steps of "rexide pick -". The CLI stages the
// items from stdin under a token and waits. The block opens a picker with that
// token, and closes it with a result.
func TestStageAndWait(t *testing.T) {
	dir := sockDir(t)
	_, block := testServer(t, Options{Dir: dir})
	cli := dial(t, dir)
	call[map[string]any](t, cli, "picker.stage", map[string]any{"token": "tok", "spec": map[string]any{"source": "items", "items": []any{map[string]any{"text": "red"}, map[string]any{"text": "green"}}}})
	got := make(chan Result, 1)
	go func() {
		var r Result
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := cli.Call(ctx, "picker.wait", map[string]any{"token": "tok"}, &r); err != nil {
			r.Action = "error: " + err.Error()
		}
		got <- r
	}()
	time.Sleep(20 * time.Millisecond) // the wait may come before the open, or after
	open := call[struct {
		ID string `json:"id"`
	}](t, block, "picker.open", map[string]any{"spec": map[string]any{"source": "files", "name": "select"}, "token": "tok"})
	if rows := strings.Join(settle(t, block, open.ID, "gr").texts(), ","); rows != "green" {
		t.Fatalf("rows = %q, want the staged items", rows)
	}
	call[map[string]any](t, block, "picker.close", map[string]any{"id": open.ID, "result": map[string]any{"action": "confirm", "items": []any{map[string]any{"text": "green"}}}})
	select {
	case r := <-got:
		if r.Action != "confirm" || len(r.Items) != 1 || r.Items[0].Text != "green" {
			t.Fatalf("wait = %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("picker.wait never answered")
	}
}
