// Package integration tests the picker from end to end.
//
// Each test starts its own Rex server, with a config that loads the Lua files
// of this checkout and a rexide binary built from it. The test sends keys to
// the picker with the rex CLI, and checks what arrives in the app underneath.
//
// The tests are slow and need rex, so they run only with the -integration
// flag:
//
//	go test ./test/integration -integration -v
//
// These environment variables choose the binaries to test:
//
//	REXIDE_REX   the rex binary (default: rex on PATH)
//	REXIDE_BIN   the rexide binary (default: built from this checkout)
//	NEOREX_BIN   the neorex binary (default: neorex on PATH)
//
// The neorex test is skipped if there is no neorex binary. The tests never use
// your own Rex server.
package integration

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexrlocke/rexide/internal/proto"
)

var integration = flag.Bool("integration", false, "run the end-to-end tests against an isolated Rex server")

// wait is the longest time that anything may take to appear on the screen.
const wait = 15 * time.Second

// env is an isolated Rex server and the paths that it uses.
type env struct {
	rex    string // the rex binary
	bin    string // rexide
	sock   string // the Rex server's socket
	rxd    string // REXIDE_DIR
	work   string // the fixture tree blocks start in
	tmp    string // TMPDIR for blocks: short, so neorex's sockets fit
	fake   string // a directory with the fake claude
	server *exec.Cmd
}

// shortDir returns a new directory under /tmp. The paths from t.TempDir can
// exceed the limit of 104 bytes that macOS sets for a socket path.
func shortDir(t *testing.T, prefix string) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		t.Fatal(err)
	}
	// On macOS, /tmp is a link to /private/tmp, and blocks report the real
	// path.
	if r, err := filepath.EvalSymlinks(d); err == nil {
		d = r
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func lookOrSkip(t *testing.T, envVar, name string) string {
	t.Helper()
	if p := os.Getenv(envVar); p != "" {
		return p
	}
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s not found (set %s)", name, envVar)
	}
	return p
}

// rexideBin returns $REXIDE_BIN, or builds rexide from this checkout.
func rexideBin(t *testing.T, dir string) string {
	t.Helper()
	if b := os.Getenv("REXIDE_BIN"); b != "" {
		return b
	}
	out := filepath.Join(dir, "rexide")
	cmd := exec.Command("go", "build", "-o", out, "../../cmd/rexide")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, b)
	}
	return out
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// start runs a new Rex server with a config that loads the Lua files of this
// checkout. The server and its directory are removed after the test. Each
// extra option is a Lua table field to pass to setup, such as "hidden = true".
func start(t *testing.T, extraOptions ...string) *env {
	t.Helper()
	if !*integration {
		t.Skip("end-to-end: run with -integration")
	}
	d := shortDir(t, "rxi")
	e := &env{
		rex:  lookOrSkip(t, "REXIDE_REX", "rex"),
		sock: filepath.Join(d, "rex.sock"),
		rxd:  filepath.Join(d, "rxd"),
		work: filepath.Join(d, "work"),
		tmp:  filepath.Join(d, "t"),
		fake: filepath.Join(d, "fake"),
	}
	e.bin = rexideBin(t, d)
	lua, err := filepath.Abs("../../lua")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.work, "a.txt"), "alpha one\nalpha two\nalpha three\n")
	write(t, filepath.Join(e.work, "b.txt"), "bravo\n")
	write(t, filepath.Join(e.work, "docs", "My Notes.md"), "notes\nline two here\nline three\n")
	// These lines are wider than any preview, to test that they are cut.
	write(t, filepath.Join(e.work, "wide.txt"), strings.Repeat(strings.Repeat("wide ", 60)+"\n", 40))
	os.MkdirAll(e.tmp, 0o700)
	// Build the stand-in for Claude Code as a program named claude. Rex
	// detects Claude Code by its process name and argv0.
	if out, err := exec.Command("go", "build", "-o", filepath.Join(e.fake, "claude"), "./testdata/fakeclaude").CombinedOutput(); err != nil {
		t.Fatalf("building the fake claude: %v\n%s", err, out)
	}
	write(t, filepath.Join(d, "init.lua"), fmt.Sprintf(`local lua = %q
package.path = lua .. "/?.lua;" .. lua .. "/?/init.lua;" .. package.path
require("rexide.picker").setup({ bin = %q, bind = false, layouts = { "default", "vertical", "ivy_split" }, keys = { ["ctrl+l"] = "cycle_layout" }, %s })
`, lua, e.bin, strings.Join(extraOptions, ", ")))

	cmd := exec.Command(e.rex, "server", "run", "--listen", "unix://"+e.sock, "--state-dir", filepath.Join(d, "state"),
		"--config", filepath.Join(d, "init.lua"), "--restore=false")
	// Blocks inherit the server's environment. Set it so that rex and rexide
	// inside them reach this server and never the user's own.
	cmd.Env = append(cleanEnv(), "REX_SERVER=unix://"+e.sock, "REXIDE_DIR="+e.rxd, "TMPDIR="+e.tmp)
	logf, err := os.Create(filepath.Join(d, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	e.server = cmd
	t.Cleanup(func() {
		cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
		}
		e.stopRexide()
		logf.Close()
		if t.Failed() {
			b, _ := os.ReadFile(filepath.Join(d, "server.log"))
			t.Logf("rex server log, its warnings and errors:\n%s", problems(string(b)))
		}
	})
	deadline := time.Now().Add(wait)
	for {
		if c, err := net.Dial("unix", e.sock); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the rex server never listened")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return e
}

// cleanEnv returns the current environment without the variables that refer to
// a Rex server.
func cleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "REX_SERVER", "REX_SESSION", "REX_BLOCK", "REXIDE_DIR", "TMPDIR", "XDG_RUNTIME_DIR":
			continue
		}
		out = append(out, kv)
	}
	return out
}

// problems returns the last 20 warnings and errors in a log.
func problems(log string) string {
	var out []string
	for _, l := range strings.Split(log, "\n") {
		if strings.Contains(l, " WARN ") || strings.Contains(l, " ERROR ") || strings.Contains(l, "rexide:") {
			out = append(out, l)
		}
	}
	if len(out) > 20 {
		out = out[len(out)-20:]
	}
	return strings.Join(out, "\n")
}

// stopRexide stops the rexide server that the config started.
func (e *env) stopRexide() {
	nc, err := net.DialTimeout("unix", filepath.Join(e.rxd, "rexide.sock"), time.Second)
	if err != nil {
		return
	}
	c := proto.NewConn(nc, nc, nc)
	go c.Serve(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c.Call(ctx, "server.stop", nil, nil)
	c.Close()
}

// call calls a method of the rexide server directly, as an app does.
func (e *env) call(t *testing.T, method string, params, out any) error {
	t.Helper()
	nc, err := net.DialTimeout("unix", filepath.Join(e.rxd, "rexide.sock"), time.Second)
	if err != nil {
		return err
	}
	c := proto.NewConn(nc, nc, nc)
	go c.Serve(context.Background())
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return c.Call(ctx, method, params, out)
}

// r runs the rex CLI against the test server and returns its output.
func (e *env) r(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command(e.rex, append([]string{"-S", "unix://" + e.sock}, args...)...)
	cmd.Env = append(cleanEnv(), "REX_SERVER=unix://"+e.sock)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rex %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

type blockInfo struct {
	ID     string `json:"block_id"`
	Flavor string `json:"flavor"`
	Layer  string `json:"layer_id"`
}

func (e *env) blocks(t *testing.T, session string) []blockInfo {
	t.Helper()
	var res struct {
		Blocks []blockInfo `json:"blocks"`
	}
	if err := json.Unmarshal([]byte(e.r(t, "block", "ls", "-s", session, "--json")), &res); err != nil {
		t.Fatal(err)
	}
	return res.Blocks
}

// session starts a Rex session with one block, which runs argv in the fixture
// tree. It sizes the block as a client would, and returns its ID.
func (e *env) session(t *testing.T, label string, argv ...string) (session, block string) {
	t.Helper()
	session = strings.TrimSpace(e.r(t, append([]string{"new", label, "--cwd", e.work, "--shell=none", "--"}, argv...)...))
	bs := e.blocks(t, session)
	if len(bs) != 1 {
		t.Fatalf("session %s has %d blocks, want 1", session, len(bs))
	}
	e.resize(t, bs[0].ID)
	return session, bs[0].ID
}

// resize sets the size of a block. A block without a client has no size, and a
// Lua block does not start until it has one.
func (e *env) resize(t *testing.T, block string) {
	t.Helper()
	e.r(t, "block", "call", "-b", block, "resize", `{"columns":120,"rows":36}`)
}

func (e *env) screen(t *testing.T, block string) string {
	t.Helper()
	return e.r(t, "capture", "-b", block, "--trim")
}

// waitFor waits until the screen of block contains want, and returns the
// screen. If that never happens, it fails the test and shows the screen.
func (e *env) waitFor(t *testing.T, block, want string) string {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		s := e.screen(t, block)
		if strings.Contains(s, want) {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("never saw %q in %s; the screen:\n%s", want, block, s)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitWithout waits until the screen of block no longer contains gone.
func (e *env) waitWithout(t *testing.T, block, gone string) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		s := e.screen(t, block)
		if !strings.Contains(s, gone) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%q never left %s; the screen:\n%s", gone, block, s)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// openPicker runs a picker action over block. It returns the picker's block
// once it has drawn.
func (e *env) openPicker(t *testing.T, block, action string, args map[string]any) string {
	t.Helper()
	argv := []string{"do", action, "-b", block}
	if args != nil {
		b, _ := json.Marshal(args)
		argv = append(argv, "--args", string(b))
	}
	var res struct {
		Blocks []string `json:"block_ids"`
	}
	out := e.r(t, argv...)
	if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Blocks) != 1 {
		t.Fatalf("rex do %s: %s", action, out)
	}
	p := res.Blocks[0]
	e.resize(t, p)
	// Every layout shows the hint in the footer once it has drawn.
	e.waitFor(t, p, "⏎")
	return p
}

// typeQuery types q into the picker one key at a time, then waits until want
// is the item under the cursor.
func (e *env) typeQuery(t *testing.T, picker, q, want string) {
	t.Helper()
	e.typeRaw(t, picker, q)
	e.waitFor(t, picker, "▌  "+want)
}

// typeRaw types q into the picker one key at a time.
func (e *env) typeRaw(t *testing.T, picker, q string) {
	t.Helper()
	var keys []string
	for _, k := range strings.Split(q, "") {
		if k == " " {
			k = "space"
		}
		keys = append(keys, k)
	}
	e.r(t, append([]string{"send-key", "-b", picker}, keys...)...)
}

// gone waits for block to close.
func (e *env) gone(t *testing.T, session, block string) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		found := false
		for _, b := range e.blocks(t, session) {
			found = found || b.ID == block
		}
		if !found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never closed; its screen:\n%s", block, e.screen(t, block))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitReceiver waits for an app to register for block, and returns its
// registration.
func (e *env) waitReceiver(t *testing.T, block, kind string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		var r map[string]any
		e.call(t, "receiver.find", map[string]any{"block": block}, &r)
		if r != nil && r["kind"] == kind {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s registered for %s (got %v)", kind, block, r)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// nvimExpr evaluates expr in the Neovim that is listening on sock.
func nvimExpr(t *testing.T, nvim, sock, expr string) string {
	t.Helper()
	out, err := exec.Command(nvim, "--server", sock, "--remote-expr", expr).CombinedOutput()
	if err != nil {
		t.Fatalf("nvim --remote-expr %s: %v\n%s", expr, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestPickInto opens a picker over each kind of program and picks a file. The
// file must arrive in the form that the program expects.
func TestPickInto(t *testing.T) {
	e := start(t)
	cases := []struct {
		name string
		// argv is the command that the block runs. "{fake}" stands for the
		// directory of the fake programs.
		argv []string
		// ready is text that shows that the program is waiting for input.
		ready  string
		action string
		args   map[string]any
		query  string
		// row is the item under the cursor once the query is complete.
		row string
		// hint is the footer's description of what Enter does.
		hint string
		want string
		// split reports whether the picker opens as a split instead of a
		// float.
		split bool
	}{
		{name: "bash: a path quoted for the shell", argv: []string{"/bin/bash", "--norc", "--noprofile"}, ready: "$",
			action: "rexide_files", query: "notes", row: "docs/My Notes.md", hint: "path → bash", want: "'docs/My Notes.md'"},
		{name: "zsh: a path quoted for the shell", argv: []string{"/bin/zsh", "-f"}, ready: "%",
			action: "rexide_files", query: "notes", row: "docs/My Notes.md", hint: "path → zsh", want: "'docs/My Notes.md'"},
		{name: "Claude Code: @path, quoted for its spaces", argv: []string{"{fake}/claude"},
			action: "rexide_files", query: "notes", row: "docs/My Notes.md", hint: "@path → Claude Code", want: `@"docs/My Notes.md"`},
		{name: "Claude Code: a grep hit is @path#Lline", argv: []string{"{fake}/claude"},
			action: "rexide_grep", query: "line two", row: "docs/My Notes.md", hint: "@path#L1 → Claude Code", want: `@"docs/My Notes.md#L2"`},
		{name: "a split layout", argv: []string{"/bin/bash", "--norc", "--noprofile"}, ready: "$",
			action: "rexide_files", args: map[string]any{"layout": "ivy_split"}, query: "btxt", row: "b.txt", hint: "path → bash", want: "b.txt", split: true},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			argv := make([]string, len(tc.argv))
			for j, a := range tc.argv {
				argv[j] = strings.ReplaceAll(a, "{fake}", e.fake)
			}
			session, block := e.session(t, fmt.Sprintf("s%d", i), argv...)
			if tc.ready != "" {
				e.waitFor(t, block, tc.ready)
			}
			picker := e.openPicker(t, block, tc.action, tc.args)
			e.typeQuery(t, picker, tc.query, tc.row)
			e.waitFor(t, picker, tc.hint)
			if tc.split {
				var originLayer, pickerLayer string
				for _, b := range e.blocks(t, session) {
					if b.ID == block {
						originLayer = b.Layer
					}
					if b.ID == picker {
						pickerLayer = b.Layer
					}
				}
				if originLayer == "" || originLayer != pickerLayer {
					t.Fatalf("the picker's layer is %q, the block's %q: want a split beside it", pickerLayer, originLayer)
				}
			}
			e.r(t, "send-key", "-b", picker, "enter")
			e.gone(t, session, picker)
			e.waitFor(t, block, tc.want)
		})
	}
}

// TestPreview checks that the preview stays inside its box. A line that is too
// wide, including its line number, must stop at the border.
func TestPreview(t *testing.T) {
	e := start(t)
	cases := []struct {
		name  string
		args  map[string]any
		query string
		row   string
		// shown is text that the preview shows once it has drawn.
		shown string
	}{
		{name: "lines wider than the box, beside the list", query: "widetxt", row: "wide.txt", shown: "1 wide wide"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, block := e.session(t, fmt.Sprintf("p%d", i), "/bin/bash", "--norc", "--noprofile")
			e.waitFor(t, block, "$")
			picker := e.openPicker(t, block, "rexide_files", tc.args)
			e.typeQuery(t, picker, tc.query, tc.row)
			s := e.waitFor(t, picker, tc.shown)
			// The preview is the box on the right, so each row must end at its
			// border.
			for n, line := range strings.Split(s, "\n") {
				if line == "" {
					continue
				}
				r := []rune(line)
				if last := r[len(r)-1]; !strings.ContainsRune("│╮╯─", last) {
					t.Fatalf("row %d runs past the preview's border (ends in %q):\n%s", n+1, last, s)
				}
			}
			e.r(t, "send-key", "-b", picker, "escape")
		})
	}
}

// TestBorders draws the picker with each border style and a footer.
func TestBorders(t *testing.T) {
	e := start(t)
	cases := []struct {
		name   string
		layout map[string]any
		// want holds text that the picker shows once it has drawn.
		want []string
	}{
		{name: "double", layout: map[string]any{"border": "double"}, want: []string{"╔", "╝"}},
		{name: "bold", layout: map[string]any{"border": "bold"}, want: []string{"┏", "┛"}},
		{name: "single", layout: map[string]any{"border": "single"}, want: []string{"┌", "┘"}},
		{name: "a footer on the bottom border", layout: map[string]any{"footer": "{title} footer", "footer_pos": "right"},
			want: []string{" Files footer ╯"}},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, block := e.session(t, fmt.Sprintf("b%d", i), "/bin/bash", "--norc", "--noprofile")
			e.waitFor(t, block, "$")
			picker := e.openPicker(t, block, "rexide_files", map[string]any{
				"layout": map[string]any{"preset": "vertical", "layout": tc.layout},
			})
			for _, w := range tc.want {
				e.waitFor(t, picker, w)
			}
			e.r(t, "send-key", "-b", picker, "escape")
		})
	}
}

// TestRexPreset checks that the rex preset draws no lines, and that the picker
// follows the terminal's theme. With the default options, every colour must come
// from the palette, so there must be no RGB colours.
func TestRexPreset(t *testing.T) {
	e := start(t)
	write(t, filepath.Join(e.work, "code.go"), "package code\n\nfunc Code() {}\n")
	_, block := e.session(t, "rex", "/bin/bash", "--norc", "--noprofile")
	e.waitFor(t, block, "$")
	picker := e.openPicker(t, block, "rexide_files", map[string]any{"layout": "rex"})
	e.waitFor(t, picker, "Files")
	e.typeRaw(t, picker, "codego")
	s := e.waitFor(t, picker, " 1 package code")
	for _, want := range []string{" ❯ codego", "\n     code.go", "^O preview  ^/ keys   1/"} {
		if !strings.Contains(s, want) {
			t.Fatalf("no %q:\n%s", want, s)
		}
	}
	if strings.ContainsAny(s, "╭╮╰╯─│▌▘▝▖▗") {
		t.Fatalf("want no lines and no marker:\n%s", s)
	}
	// bat colours the preview shortly after the plain text appears.
	const coloured = "\x1b[38;5;5m\x1b[48;5;0mpackage"
	deadline := time.Now().Add(wait)
	for {
		s = strings.ReplaceAll(e.r(t, "capture", "-b", picker, "--format=vt"), "\x1b[0m", "")
		if strings.Contains(s, coloured) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the preview has no palette colours:\n%q", s)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if strings.Contains(s, "38;2;") || strings.Contains(s, "48;2;") {
		t.Fatalf("the picker uses RGB colours:\n%q", s)
	}
	e.typeRaw(t, picker, "zzz")
	e.waitFor(t, picker, "          No results")
	e.r(t, "send-key", "-b", picker, "escape")
}

// TestCycleLayout presses a key that is bound to cycle_layout. A float changes
// to another float in place. A change to a split opens the picker again with
// the same query.
func TestCycleLayout(t *testing.T) {
	e := start(t)
	session, block := e.session(t, "cycle", "/bin/bash", "--norc", "--noprofile")
	e.waitFor(t, block, "$")
	picker := e.openPicker(t, block, "rexide_files", nil)
	e.typeQuery(t, picker, "btxt", "b.txt")

	// Both default and vertical are floats, so the block stays the same.
	e.r(t, "send-key", "-b", picker, "ctrl+l")
	e.waitFor(t, picker, "layout: vertical")
	e.waitFor(t, picker, "▌  b.txt")

	// ivy_split is a split, so the picker opens again and keeps its query.
	e.r(t, "send-key", "-b", picker, "ctrl+l")
	e.gone(t, session, picker)
	var split blockInfo
	deadline := time.Now().Add(wait)
	for split.ID == "" {
		var origin string
		for _, b := range e.blocks(t, session) {
			if b.ID == block {
				origin = b.Layer
			}
		}
		for _, b := range e.blocks(t, session) {
			if b.Flavor == "dev.rexide.picker" && b.Layer == origin {
				split = b
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no picker opened beside the block; blocks: %+v", e.blocks(t, session))
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.resize(t, split.ID)
	e.waitFor(t, split.ID, "> btxt")
	e.waitFor(t, split.ID, "▌  b.txt")
	e.r(t, "send-key", "-b", split.ID, "escape")
}

// TestToggleKeys checks the default keys of the toggles, the plain path and
// the query history.
func TestToggleKeys(t *testing.T) {
	e := start(t)
	write(t, filepath.Join(e.work, ".dotted.txt"), "dotted\n")
	write(t, filepath.Join(e.work, ".ignore"), "skipped.txt\n")
	write(t, filepath.Join(e.work, "skipped.txt"), "skipped\n")
	_, block := e.session(t, "toggles", "/bin/bash", "--norc", "--noprofile")
	e.waitFor(t, block, "$")

	for _, tc := range []struct{ name, key, query, row string }{
		{name: "hidden", key: "ctrl+.", query: "dotted", row: ".dotted.txt"},
		{name: "ignored", key: "ctrl+x", query: "skipped", row: "skipped.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "ignored" {
				needRg(t) // find, the fallback, reads no ignore files
			}
			picker := e.openPicker(t, block, "rexide_files", nil)
			e.typeRaw(t, picker, tc.query)
			e.waitFor(t, picker, "No results")
			e.r(t, "send-key", "-b", picker, tc.key)
			e.waitFor(t, picker, "▌  "+tc.row)
			e.r(t, "send-key", "-b", picker, "escape")
		})
	}

	t.Run("preview, plain path and earlier queries", func(t *testing.T) {
		picker := e.openPicker(t, block, "rexide_files", nil)
		e.typeQuery(t, picker, "btxt", "b.txt")
		e.waitFor(t, picker, "bravo")
		e.r(t, "send-key", "-b", picker, "ctrl+o")
		e.waitWithout(t, picker, "bravo")
		e.r(t, "send-key", "-b", picker, "ctrl+o")
		e.waitFor(t, picker, "bravo")
		e.r(t, "send-key", "-b", picker, "shift+enter")
		e.waitFor(t, block, "b.txt")

		picker = e.openPicker(t, block, "rexide_files", nil)
		e.r(t, "send-key", "-b", picker, "shift+up")
		e.waitFor(t, picker, "> btxt")
		e.r(t, "send-key", "-b", picker, "shift+down")
		e.waitWithout(t, picker, "> btxt")
		e.r(t, "send-key", "-b", picker, "escape")
	})

	t.Run("regex", func(t *testing.T) {
		needRg(t)
		picker := e.openPicker(t, block, "rexide_grep", nil)
		e.typeRaw(t, picker, "br.vo")
		e.waitFor(t, picker, "bravo")
		e.r(t, "send-key", "-b", picker, "ctrl+r")
		e.waitFor(t, picker, "No results")
		e.r(t, "send-key", "-b", picker, "escape")
	})
}

// needRg skips a test that depends on ripgrep if it is not installed.
func needRg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("needs rg on PATH")
	}
}

// pluginInit writes an init.lua that loads the Neovim plugin of this checkout
// and calls its setup function. It returns the path of the file.
func (e *env) pluginInit(t *testing.T) string {
	t.Helper()
	plugin, err := filepath.Abs("../../nvim")
	if err != nil {
		t.Fatal(err)
	}
	init := filepath.Join(e.tmp, "init.lua")
	write(t, init, fmt.Sprintf("vim.opt.rtp:prepend(%q)\nrequire('rexide').setup()\n", plugin))
	return init
}

// TestNeovim picks files over a Neovim that has rexide's plugin. Each file
// must open through the plugin, and nothing may be typed into Neovim.
func TestNeovim(t *testing.T) {
	e := start(t)
	nvim := lookOrSkip(t, "REXIDE_NVIM", "nvim")
	init := e.pluginInit(t)
	nsock := filepath.Join(e.tmp, "n.sock")
	session, block := e.session(t, "nvim", nvim, "--clean", "-u", init, "--listen", nsock, "a.txt")
	e.waitFor(t, block, "alpha one")
	r := e.waitReceiver(t, block, "nvim")
	if r["name"] != "Neovim" {
		t.Fatalf("registered as %v, want Neovim", r["name"])
	}

	cases := []struct {
		name  string
		key   string // what picks
		query string
		row   string
		file  string
		wins  string
	}{
		{name: "Enter edits", key: "enter", query: "btxt", row: "b.txt", file: "b.txt", wins: "1"},
		{name: "ctrl+v opens a vertical split", key: "ctrl+v", query: "notes", row: "docs/My Notes.md", file: "My Notes.md", wins: "2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			picker := e.openPicker(t, block, "rexide_files", nil)
			e.typeQuery(t, picker, tc.query, tc.row)
			e.waitFor(t, picker, "open → Neovim")
			e.r(t, "send-key", "-b", picker, tc.key)
			e.gone(t, session, picker)
			deadline := time.Now().Add(wait)
			for nvimExpr(t, nvim, nsock, `expand("%:t")`) != tc.file {
				if time.Now().After(deadline) {
					t.Fatalf("Neovim shows %q, want %q", nvimExpr(t, nvim, nsock, `expand("%:t")`), tc.file)
				}
				time.Sleep(50 * time.Millisecond)
			}
			if got := nvimExpr(t, nvim, nsock, `winnr("$")`); got != tc.wins {
				t.Fatalf("Neovim has %s windows, want %s", got, tc.wins)
			}
			// Nothing was typed: the command line is empty and the buffer is
			// unchanged.
			if got := nvimExpr(t, nvim, nsock, `&modified`); got != "0" {
				t.Fatalf("the buffer was modified: keys were typed into Neovim")
			}
		})
	}
}

// TestNeorex picks files over the panes of neorex, with rexide's Neovim plugin
// loaded. Each file must open in the window of the pane it was picked over.
func TestNeorex(t *testing.T) {
	e := start(t)
	neorex := lookOrSkip(t, "NEOREX_BIN", "neorex")
	nvim := lookOrSkip(t, "REXIDE_NVIM", "nvim")
	session, block := e.session(t, "neorex", neorex, "--clean", "-u", e.pluginInit(t), "a.txt")
	e.waitFor(t, block, "alpha one")
	e.waitReceiver(t, block, "neorex")
	socks, _ := filepath.Glob(filepath.Join(e.tmp, "neorex-*.nvim.sock"))
	if len(socks) != 1 {
		t.Fatalf("neorex's Neovim sockets: %v, want one", socks)
	}
	nsock := socks[0]
	names := func() string {
		return nvimExpr(t, nvim, nsock, `join(map(nvim_list_wins(), {_, w -> fnamemodify(bufname(winbufnr(w)), ":t")}), ",")`)
	}

	// Open a second pane with :vsplit.
	e.r(t, "send", "-b", block, ":vsplit\r")
	var second string
	deadline := time.Now().Add(wait)
	for second == "" {
		for _, b := range e.blocks(t, session) {
			if b.ID != block && b.Flavor == "com.superlogical.terminal.shell" {
				second = b.ID
			}
		}
		if second == "" && time.Now().After(deadline) {
			t.Fatal("neorex never opened a second pane")
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.resize(t, second)
	e.waitReceiver(t, second, "neorex")
	r := e.waitReceiver(t, block, "neorex")
	if bs, _ := r["blocks"].([]any); len(bs) != 2 {
		t.Fatalf("neorex registered %v, want both panes", r["blocks"])
	}

	cases := []struct {
		name   string
		over   string // the pane picked over
		action string
		query  string
		row    string
		// shows is text that must appear in the pane that was picked over, and
		// keeps is text that must remain in the other pane.
		shows, keeps string
	}{
		{name: "files, over the second pane: opens there", over: second, action: "rexide_files", query: "btxt", row: "b.txt",
			shows: "bravo", keeps: "alpha one"},
		{name: "a grep hit, over the first pane: opens there", over: block, action: "rexide_grep", query: "line three", row: "docs/My Notes.md",
			shows: "line two here", keeps: "bravo"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			picker := e.openPicker(t, tc.over, tc.action, nil)
			e.typeQuery(t, picker, tc.query, tc.row)
			e.waitFor(t, picker, "open → neorex")
			e.r(t, "send-key", "-b", picker, "enter")
			e.gone(t, session, picker)
			e.waitFor(t, tc.over, tc.shows)
			other := block
			if tc.over == block {
				other = second
			}
			if s := e.screen(t, other); !strings.Contains(s, tc.keeps) {
				t.Fatalf("the other pane lost %q; windows: %s; its screen:\n%s", tc.keeps, names(), s)
			}
		})
	}
}
