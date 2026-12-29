package integration

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The tests in this file press ctrl+y in the picker, which changes where a pick
// opens.

// terminalFlavor is the flavor of Rex's terminal blocks.
const terminalFlavor = "com.superlogical.terminal.shell"

// sessionView is the part of the result of session.view that the tests check.
type sessionView struct {
	ActiveWindow string `json:"active_window_id"`
	Windows      []struct {
		ID           string `json:"window_id"`
		FocusedBlock string `json:"focused_block_id"`
		Layers       []struct {
			Layout layoutNode  `json:"layout"`
			Blocks []blockInfo `json:"blocks"`
		} `json:"layers"`
	} `json:"windows"`
}

// layoutNode is a block, or a split of two nodes.
type layoutNode struct {
	Block string `json:"block_id"`
	Split *struct {
		Direction string     `json:"direction"`
		Before    layoutNode `json:"before"`
		After     layoutNode `json:"after"`
	} `json:"split"`
}

// sessionView returns the windows, blocks and focus of the session.
func (e *env) sessionView(t *testing.T, session string) sessionView {
	t.Helper()
	var v sessionView
	if err := json.Unmarshal([]byte(e.r(t, "api", "call", "session.view", fmt.Sprintf(`{"session_id":%q}`, session))), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// focusedBlock returns the block that has the focus in the session.
func (e *env) focusedBlock(t *testing.T, session string) string {
	t.Helper()
	v := e.sessionView(t, session)
	for _, w := range v.Windows {
		if w.ID == v.ActiveWindow {
			return w.FocusedBlock
		}
	}
	return ""
}

// waitFocus waits until block has the focus.
func (e *env) waitFocus(t *testing.T, session, block string) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for e.focusedBlock(t, session) != block {
		if time.Now().After(deadline) {
			t.Fatalf("%s has the focus, want %s", e.focusedBlock(t, session), block)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitNewTerminal waits for a terminal block that is not in known. It sizes the
// block and returns its ID.
func (e *env) waitNewTerminal(t *testing.T, session string, known []blockInfo) string {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		for _, b := range e.blocks(t, session) {
			if b.Flavor == terminalFlavor && !slices.ContainsFunc(known, func(k blockInfo) bool { return k.ID == b.ID }) {
				e.resize(t, b.ID)
				return b.ID
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no new pane opened")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// newTab opens a tab that runs argv in dir, and returns the ID of its block.
func (e *env) newTab(t *testing.T, session, dir string, argv ...string) string {
	t.Helper()
	known := e.blocks(t, session)
	e.r(t, append([]string{"window", "new", "-s", session, "-c", dir, "--shell=none", "--"}, argv...)...)
	return e.waitNewTerminal(t, session, known)
}

// startNeovim starts Neovim with rexide's plugin in a new tab. It returns the ID
// of its block and the path of its socket.
func (e *env) startNeovim(t *testing.T, session, dir, name string, argv ...string) (block, sock string) {
	t.Helper()
	sock = filepath.Join(e.tmp, name+".sock")
	argv = append([]string{lookOrSkip(t, "REXIDE_NVIM", "nvim"), "--clean", "-n", "-u", e.pluginInit(t), "--listen", sock}, argv...)
	block = e.newTab(t, session, dir, argv...)
	e.waitReceiver(t, block, "nvim")
	return block, sock
}

// waitFile waits until the Neovim that listens on sock shows the named file.
func waitFile(t *testing.T, sock, name string) {
	t.Helper()
	nvim := lookOrSkip(t, "REXIDE_NVIM", "nvim")
	deadline := time.Now().Add(wait)
	for {
		got := nvimExpr(t, nvim, sock, `expand("%:t")`)
		if got == name {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Neovim shows %q, want %q", got, name)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// parentSplit finds the split that directly holds block. It returns the
// direction of the split, and whether block is its second part. If there is no
// such split, ok is false.
func parentSplit(n layoutNode, block string) (direction string, second, ok bool) {
	if n.Split == nil {
		return "", false, false
	}
	if n.Split.Before.Block == block || n.Split.After.Block == block {
		return n.Split.Direction, n.Split.After.Block == block, true
	}
	if direction, second, ok = parentSplit(n.Split.Before, block); ok {
		return direction, second, ok
	}
	return parentSplit(n.Split.After, block)
}

// TestNewEditor opens picks in a new editor. It checks where the editor opens,
// what it shows, and where the focus goes when it quits.
func TestNewEditor(t *testing.T) {
	nvim := lookOrSkip(t, "REXIDE_NVIM", "nvim")
	// The status line shows the directory, the line and the number of files.
	e := start(t, fmt.Sprintf(`editor = { %q, "--clean", "-n", "--cmd", [[set ls=2 stl=%%{getcwd()}:%%l:%%{argc()}]], "+{line}", "{path}" }`, nvim))
	session, origin := e.session(t, "new", filepath.Join(e.fake, "claude"))
	// Rex shows the tab next to one that closes, so add tabs that it could
	// wrongly go to.
	e.newTab(t, session, e.work, "/bin/bash", "--norc")
	e.newTab(t, session, e.work, "/bin/bash", "--norc")

	cases := []struct {
		name   string
		action string
		query  string
		row    string
		keys   []string // what to press, after ctrl+y
		shows  string
		// status is the status line, after the directory.
		status string
		// direction is that of the split, or "" for a new tab.
		direction string
	}{
		{name: "Enter: to the right", action: "rexide_files", query: "btxt", row: "b.txt", keys: []string{"enter"}, shows: "bravo", status: ":1:1", direction: "horizontal"},
		{name: "ctrl+s: below, a grep match at its line", action: "rexide_grep", query: "line three", row: "docs/My Notes.md", keys: []string{"ctrl+s"},
			shows: "line three", status: ":3:1", direction: "vertical"},
		{name: "ctrl+t: a new tab", action: "rexide_files", query: "btxt", row: "b.txt", keys: []string{"ctrl+t"}, shows: "bravo", status: ":1:1"},
		{name: "several files in one editor", action: "rexide_files", query: "txt", row: "", keys: []string{"ctrl+a", "enter"}, status: ":1:3", direction: "horizontal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e.r(t, "focus", origin)
			known := e.blocks(t, session)
			tabs := len(e.sessionView(t, session).Windows)
			picker := e.openPicker(t, origin, tc.action, nil)
			e.waitFor(t, picker, "→ Claude Code") // every picker starts here
			e.typeQuery(t, picker, tc.query, tc.row)
			e.r(t, "send-key", "-b", picker, "ctrl+y")
			e.waitFor(t, picker, "open → new nvim")
			e.r(t, append([]string{"send-key", "-b", picker}, tc.keys...)...)
			e.gone(t, session, picker)

			ed := e.waitNewTerminal(t, session, known)
			e.waitFor(t, ed, tc.shows)
			e.waitFor(t, ed, e.work+tc.status)
			e.waitFocus(t, session, ed)
			v := e.sessionView(t, session)
			if tc.direction == "" {
				if len(v.Windows) != tabs+1 {
					t.Fatalf("%d tabs, want one more than %d", len(v.Windows), tabs)
				}
			} else {
				direction, second, ok := parentSplit(v.Windows[0].Layers[0].Layout, ed)
				if !ok || direction != tc.direction || !second {
					t.Fatalf("the editor is in a %q split (found: %v, second: %v), want %q", direction, ok, second, tc.direction)
				}
			}
			if s := e.screen(t, origin); strings.TrimSpace(s) != "" {
				t.Fatalf("something was typed into the app under the picker:\n%s", s)
			}

			e.r(t, "send", "-b", ed, ":qa\r")
			e.gone(t, session, ed)
			e.waitFocus(t, session, origin)
		})
	}

	t.Run("the user has moved on: the focus stays", func(t *testing.T) {
		e.r(t, "focus", origin)
		known := e.blocks(t, session)
		picker := e.openPicker(t, origin, "rexide_files", nil)
		e.typeQuery(t, picker, "btxt", "b.txt")
		e.r(t, "send-key", "-b", picker, "ctrl+y")
		e.waitFor(t, picker, "open → new nvim")
		e.r(t, "send-key", "-b", picker, "ctrl+t")
		ed := e.waitNewTerminal(t, session, known)
		e.waitFor(t, ed, "bravo")
		other := e.sessionView(t, session).Windows[1].FocusedBlock
		e.r(t, "focus", other)
		time.Sleep(200 * time.Millisecond) // the block hears of it as an event
		e.r(t, "send", "-b", ed, ":qa\r")
		e.gone(t, session, ed)
		time.Sleep(200 * time.Millisecond)
		if got := e.focusedBlock(t, session); got != other {
			t.Fatalf("the focus moved to %s, want it to stay on %s", got, other)
		}
	})
}

// TestRunningEditor sends picks from another app to a Neovim that is already
// running.
func TestRunningEditor(t *testing.T) {
	e := start(t, `editor = { "my-editor", "{path}" }`)
	session, origin := e.session(t, "running", filepath.Join(e.fake, "claude"))
	docs := filepath.Join(e.work, "docs")
	first, firstSock := e.startNeovim(t, session, e.work, "one", "a.txt")
	e.waitFor(t, first, "alpha one")

	// open opens a picker over the origin, finds a file, and presses ctrl+y
	// until the target is a running editor.
	open := func(t *testing.T, query, row, hint string) string {
		t.Helper()
		e.r(t, "focus", origin)
		picker := e.openPicker(t, origin, "rexide_files", nil)
		e.waitFor(t, picker, "@path → Claude Code")
		e.typeQuery(t, picker, query, row)
		e.r(t, "send-key", "-b", picker, "ctrl+y", "ctrl+y")
		e.waitFor(t, picker, hint)
		return picker
	}

	t.Run("one: it opens there, in another tab", func(t *testing.T) {
		picker := open(t, "btxt", "b.txt", "open → Neovim (work)")
		e.r(t, "send-key", "-b", picker, "enter")
		e.gone(t, session, picker)
		waitFile(t, firstSock, "b.txt")
		e.waitFocus(t, session, first)
	})

	t.Run("over that editor, there is no other", func(t *testing.T) {
		picker := e.openPicker(t, first, "rexide_files", nil)
		e.waitFor(t, picker, "open → Neovim")
		e.r(t, "send-key", "-b", picker, "ctrl+y")
		e.waitFor(t, picker, "new my-editor")
		e.r(t, "send-key", "-b", picker, "ctrl+y")
		e.waitWithout(t, picker, "new my-editor")
		if s := e.screen(t, picker); strings.Contains(s, "(work)") {
			t.Fatalf("it offers the editor under the picker:\n%s", s)
		}
		e.r(t, "send-key", "-b", picker, "escape")
	})

	t.Run("an editor in another session isn't offered", func(t *testing.T) {
		other, block := e.session(t, "other", filepath.Join(e.fake, "claude"))
		picker := e.openPicker(t, block, "rexide_files", nil)
		e.r(t, "send-key", "-b", picker, "ctrl+y")
		e.waitFor(t, picker, "new my-editor")
		e.r(t, "send-key", "-b", picker, "ctrl+y")
		e.waitFor(t, picker, "@path → Claude Code")
		e.r(t, "kill", other)
	})

	second, secondSock := e.startNeovim(t, session, docs, "two", "My Notes.md")

	t.Run("several: it asks which", func(t *testing.T) {
		picker := open(t, "atxt", "a.txt", "open → running editor (2)…")
		e.r(t, "send-key", "-b", picker, "enter")
		e.waitFor(t, picker, "Neovim  "+e.work+"  b.txt")
		e.waitFor(t, picker, "Neovim  "+docs+"  My Notes.md")
		// esc goes back to the files, with the query.
		e.r(t, "send-key", "-b", picker, "escape")
		e.waitFor(t, picker, "❯ atxt")
		e.waitCurrentRow(t, picker, "a.txt")
		// ctrl+v keeps its meaning through the list.
		e.r(t, "send-key", "-b", picker, "ctrl+v")
		e.waitFor(t, picker, "My Notes.md")
		e.typeRaw(t, picker, "docs")
		e.waitCurrentRow(t, picker, "Neovim  "+docs)
		e.r(t, "send-key", "-b", picker, "enter")
		e.gone(t, session, picker)
		waitFile(t, secondSock, "a.txt")
		if got := nvimExpr(t, lookOrSkip(t, "REXIDE_NVIM", "nvim"), secondSock, `winnr("$")`); got != "2" {
			t.Fatalf("Neovim has %s windows, want 2", got)
		}
		e.waitFocus(t, session, second)
	})

	t.Run("suspended: a message, and the picker stays", func(t *testing.T) {
		// Start an editor from a shell, so that ctrl+z has somewhere to go.
		alone, block := e.session(t, "alone", filepath.Join(e.fake, "claude"))
		shell := e.newTab(t, alone, e.work, "/bin/bash", "--norc", "--noprofile")
		sock := filepath.Join(e.tmp, "z.sock")
		e.r(t, "send", "-b", shell, fmt.Sprintf("%s --clean -n -u %s --listen %s a.txt\r", lookOrSkip(t, "REXIDE_NVIM", "nvim"), e.pluginInit(t), sock))
		e.waitFor(t, shell, "alpha one")
		e.waitReceiver(t, shell, "nvim")
		e.r(t, "send-key", "-b", shell, "ctrl+z")
		e.waitFor(t, shell, "Stopped")

		picker := e.openPicker(t, block, "rexide_files", nil)
		e.typeQuery(t, picker, "btxt", "b.txt")
		e.r(t, "send-key", "-b", picker, "ctrl+y", "ctrl+y")
		e.waitFor(t, picker, "open → Neovim (work)")
		e.r(t, "send-key", "-b", picker, "enter")
		e.waitFor(t, picker, "Neovim (work) is suspended")
		// The next key brings the footer back.
		e.r(t, "send-key", "-b", picker, "down")
		e.waitFor(t, picker, "open → Neovim (work)")
		e.r(t, "send-key", "-b", picker, "escape")
		e.r(t, "send", "-b", shell, "fg\r")
		waitFile(t, sock, "a.txt")
	})
}

// TestPickHasNoTargets checks that "rexide pick" always prints the choice, and
// can't open it in an editor.
func TestPickHasNoTargets(t *testing.T) {
	e := start(t)
	_, origin := e.session(t, "print", filepath.Join(e.fake, "claude"))
	picker := e.openPicker(t, origin, "rexide_files", map[string]any{"print": true})
	e.r(t, "send-key", "-b", picker, "ctrl+y")
	e.waitFor(t, picker, "rexide pick only prints")
	e.r(t, "send-key", "-b", picker, "down")
	e.waitFor(t, picker, "⏎ print")
	e.r(t, "send-key", "-b", picker, "escape")
}

// TestNeorexTarget sends picks from another app to neorex. It has several
// panes, but is one editor.
func TestNeorexTarget(t *testing.T) {
	neorex := lookOrSkip(t, "NEOREX_BIN", "neorex")
	e := start(t, fmt.Sprintf(`editor = { %q, "--clean", "+{line}", "{path}" }`, neorex))
	session, origin := e.session(t, "neorex", filepath.Join(e.fake, "claude"))
	pane := e.newTab(t, session, e.work, neorex, "--clean", "-u", e.pluginInit(t), "a.txt")
	e.waitFor(t, pane, "alpha one")
	e.waitReceiver(t, pane, "neorex")
	known := e.blocks(t, session)
	e.r(t, "send", "-b", pane, ":vsplit\r")
	second := e.waitNewTerminal(t, session, known)
	e.waitReceiver(t, second, "neorex")

	// pick opens a picker over the origin and finds a file. It presses
	// targetKeys to choose where the file opens, and then key.
	pick := func(t *testing.T, query, row, key string, targetKeys ...string) {
		t.Helper()
		e.r(t, "focus", origin)
		picker := e.openPicker(t, origin, "rexide_files", nil)
		e.typeQuery(t, picker, query, row)
		e.r(t, append([]string{"send-key", "-b", picker}, targetKeys...)...)
		if len(targetKeys) == 2 {
			e.waitFor(t, picker, "open → neorex (work)")
		} else {
			e.waitFor(t, picker, "open → new neorex")
		}
		e.r(t, "send-key", "-b", picker, key)
		e.gone(t, session, picker)
	}

	t.Run("in its current window", func(t *testing.T) {
		pick(t, "btxt", "b.txt", "enter", "ctrl+y", "ctrl+y")
		e.waitFor(t, second, "bravo")
		e.waitFocus(t, session, second)
		if s := e.screen(t, pane); !strings.Contains(s, "alpha one") {
			t.Fatalf("the other pane changed:\n%s", s)
		}
	})
	t.Run("a split gets a new pane, and the focus", func(t *testing.T) {
		known := e.blocks(t, session)
		pick(t, "notes", "docs/My Notes.md", "ctrl+s", "ctrl+y", "ctrl+y")
		split := e.waitNewTerminal(t, session, known)
		e.waitFor(t, split, "line two here")
		e.waitFocus(t, session, split)
	})
	t.Run("a new one, in a tab", func(t *testing.T) {
		known := e.blocks(t, session)
		pick(t, "btxt", "b.txt", "ctrl+t", "ctrl+y")
		ed := e.waitNewTerminal(t, session, known)
		e.waitFor(t, ed, "bravo")
		e.waitFocus(t, session, ed)
		e.r(t, "send", "-b", ed, ":qa\r")
		e.gone(t, session, ed)
		e.waitFocus(t, session, origin)
	})
}
