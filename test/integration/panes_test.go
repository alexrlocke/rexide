package integration

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openPanes opens the files picker over block, with its preview. layout is the
// layout option to use, or nil for the one from the config. It returns both
// blocks once the picker has drawn.
func (e *env) openPanes(t *testing.T, block string, layout map[string]any) (picker, preview string) {
	t.Helper()
	var res struct {
		Blocks []string `json:"block_ids"`
	}
	args, _ := json.Marshal(map[string]any{"layout": layout})
	out := e.r(t, "do", "rexide_files", "-b", block, "--args", string(args))
	if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Blocks) != 2 {
		t.Fatalf("rex do rexide_files: %s", out)
	}
	for _, b := range res.Blocks {
		e.resize(t, b)
	}
	e.waitFor(t, res.Blocks[0], "⏎")
	return res.Blocks[0], res.Blocks[1]
}

// previewFlavor is the flavor of the preview block.
const previewFlavor = "dev.rexide.preview"

// waitPreviews waits until the session has n previews, and returns their
// blocks.
func (e *env) waitPreviews(t *testing.T, session string, n int) []string {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		var ids []string
		for _, b := range e.blocks(t, session) {
			if b.Flavor == previewFlavor {
				ids = append(ids, b.ID)
			}
		}
		if len(ids) == n {
			return ids
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d previews, want %d", len(ids), n)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestPanes picks a file with the preview open, and moves the focus between the
// two panes.
func TestPanes(t *testing.T) {
	t.Parallel()
	e := start(t)
	session, block := e.session(t, "panes", "/bin/bash", "--norc", "--noprofile")
	e.waitFor(t, block, "$")
	picker, preview := e.openPanes(t, block, nil)
	e.waitFocus(t, session, picker)

	e.typeRaw(t, picker, "notes")
	e.waitFor(t, preview, "2 line two here")
	if s := e.screen(t, picker); strings.Contains(s, "line two here") {
		t.Fatalf("the picker's block draws the preview too:\n%s", s)
	}

	// A key that doesn't scroll goes from the preview to the picker, with the
	// focus. Esc moves only the focus.
	e.r(t, "focus", preview)
	e.waitFocus(t, session, preview)
	e.r(t, "send-key", "-b", preview, "down")
	e.waitFocus(t, session, preview)
	e.r(t, "send-key", "-b", preview, "escape")
	e.waitFocus(t, session, picker)
	e.r(t, "focus", preview)
	e.r(t, "send-key", "-b", preview, "m")
	e.waitFor(t, picker, "❯ notesm")
	e.waitFocus(t, session, picker)

	// Hiding the preview closes its pane, and showing it opens another.
	e.r(t, "send-key", "-b", picker, "ctrl+o")
	e.waitPreviews(t, session, 0)
	e.r(t, "send-key", "-b", picker, "ctrl+o")
	preview = e.waitPreviews(t, session, 1)[0]
	e.resize(t, preview)
	e.waitFor(t, preview, "2 line two here")
	e.waitFocus(t, session, picker)

	e.r(t, "send-key", "-b", picker, "enter")
	e.gone(t, session, picker)
	e.gone(t, session, preview)
	e.waitFor(t, block, "'docs/My Notes.md'")
}

// TestPanesTitle checks the titles that the tab bar shows while the picker or its
// preview has the focus.
func TestPanesTitle(t *testing.T) {
	e := start(t)
	_, block := e.session(t, "title", "/bin/bash", "--norc", "--noprofile")
	picker, preview := e.openPanes(t, block, nil)
	e.waitTitle(t, picker, `"Pick: work"`)
	e.typeQuery(t, picker, "notes", "docs/My Notes.md")
	e.waitTitle(t, preview, `"Pick: My Notes.md"`)
}

// TestPanesClose closes only the picker's pane. The preview must close with it.
func TestPanesClose(t *testing.T) {
	t.Parallel()
	e := start(t)
	session, block := e.session(t, "close", "/bin/bash", "--norc", "--noprofile")
	e.waitFor(t, block, "$")
	picker, preview := e.openPanes(t, block, nil)
	e.r(t, "block", "close", picker)
	e.gone(t, session, picker)
	e.gone(t, session, preview)
	e.waitFocus(t, session, block)
}

// TestPanesClosePreview closes only the preview's pane. The picker must stay
// open, get the focus, and be able to show the preview again.
func TestPanesClosePreview(t *testing.T) {
	t.Parallel()
	e := start(t)
	session, block := e.session(t, "close-preview", "/bin/bash", "--norc", "--noprofile")
	e.waitFor(t, block, "$")
	picker, preview := e.openPanes(t, block, nil)
	e.typeRaw(t, picker, "notes")
	e.waitFor(t, preview, "line two here")
	e.r(t, "focus", preview)
	e.waitFocus(t, session, preview)
	e.r(t, "block", "close", preview)
	e.gone(t, session, preview)
	e.waitFocus(t, session, picker)

	e.r(t, "send-key", "-b", picker, "ctrl+o")
	preview = e.waitPreviews(t, session, 1)[0]
	e.resize(t, preview)
	e.waitFor(t, preview, "line two here")
	e.r(t, "send-key", "-b", picker, "enter")
	e.gone(t, session, picker)
	e.gone(t, session, preview)
	e.waitFor(t, block, "'docs/My Notes.md'")
}

// TestPanesUndoableClose closes panes as the Rex app does. The app takes a
// block out of the window but keeps it running, so that the user can undo the
// close. The test does the same by detaching the block and moving it back.
func TestPanesUndoableClose(t *testing.T) {
	t.Parallel()
	e := start(t)
	open := func(t *testing.T, label string) (session, block, picker, preview string) {
		session, block = e.session(t, label, "/bin/bash", "--norc", "--noprofile")
		e.waitFor(t, block, "$")
		picker, preview = e.openPanes(t, block, nil)
		e.typeRaw(t, picker, "notes")
		e.waitFor(t, preview, "line two here")
		// Let the picker see both panes in the window.
		time.Sleep(400 * time.Millisecond)
		return session, block, picker, preview
	}
	api := func(t *testing.T, method string, params map[string]any) {
		b, _ := json.Marshal(params)
		e.r(t, "api", "call", method, string(b))
	}
	t.Run("the picker takes the preview with it", func(t *testing.T) {
		session, block, picker, preview := open(t, "undo-picker")
		api(t, "session.detach_block", map[string]any{"session_id": session, "block_id": picker})
		e.gone(t, session, preview)
		// Undoing the close brings the preview back too.
		api(t, "session.move_block", map[string]any{"session_id": session, "block_id": picker, "anchor_block_id": block})
		preview = e.waitPreviews(t, session, 1)[0]
		e.resize(t, preview)
		e.waitFor(t, preview, "line two here")
	})
	t.Run("the preview leaves the picker open", func(t *testing.T) {
		session, _, picker, preview := open(t, "undo-preview")
		api(t, "session.detach_block", map[string]any{"session_id": session, "block_id": preview})
		time.Sleep(400 * time.Millisecond)
		// Undoing the close links the two again, so they close together.
		api(t, "session.move_block", map[string]any{"session_id": session, "block_id": preview, "anchor_block_id": picker})
		time.Sleep(400 * time.Millisecond)
		e.r(t, "send-key", "-b", picker, "escape")
		e.gone(t, session, picker)
		e.gone(t, session, preview)
	})
}

// paneOrder returns the direction of the split between the picker and its
// preview, and which one comes first, as in "horizontal, the preview second".
// It returns "" if they aren't in the same layer.
func (e *env) paneOrder(t *testing.T, session, picker, preview string) string {
	t.Helper()
	for _, w := range e.sessionView(t, session).Windows {
		for _, l := range w.Layers {
			direction, second, hasPreview := parentSplit(l.Layout, preview)
			if _, _, hasPicker := parentSplit(l.Layout, picker); hasPreview && hasPicker {
				if second {
					return direction + ", the preview second"
				}
				return direction + ", the preview first"
			}
		}
	}
	return ""
}

// TestPreviewSides opens the preview on each side of the picker, and moves it
// from there with cycle_preview. The preview must stay the same block.
func TestPreviewSides(t *testing.T) {
	t.Parallel()
	e := start(t)
	want := map[string]string{
		"right": "horizontal, the preview second", "bottom": "vertical, the preview second",
		"left": "horizontal, the preview first", "top": "vertical, the preview first",
	}
	sides := []string{"right", "bottom", "left", "top"}
	for i, side := range sides {
		t.Run(side, func(t *testing.T) {
			session, block := e.session(t, "side-"+side, "/bin/bash", "--norc", "--noprofile")
			e.waitFor(t, block, "$")
			picker, preview := e.openPanes(t, block, map[string]any{"preview": side})
			e.waitFocus(t, session, picker)
			if got := e.paneOrder(t, session, picker, preview); got != want[side] {
				t.Fatalf("panes: %q, want %q", got, want[side])
			}
			e.typeRaw(t, picker, "notes")
			e.waitFor(t, preview, "line two here")
			next := sides[(i+1)%len(sides)]
			e.r(t, "send-key", "-b", picker, "ctrl+l")
			e.waitFor(t, picker, "preview: "+next)
			if got := e.paneOrder(t, session, picker, preview); got != want[next] {
				t.Fatalf("panes after moving to the %s: %q, want %q", next, got, want[next])
			}
			e.waitFocus(t, session, picker)
			// The two are still linked: the preview follows, and closes with the
			// picker.
			e.typeRaw(t, picker, "zzz")
			e.waitWithout(t, preview, "line two here")
			e.r(t, "send-key", "-b", picker, "escape")
			e.gone(t, session, picker)
			e.gone(t, session, preview)
		})
	}
}

// TestPreviewOff opens the picker without its preview. toggle_preview shows it
// on the side from the config, and cycle_preview on the next one.
func TestPreviewOff(t *testing.T) {
	t.Parallel()
	e := start(t, `layout = { preview = "left" }`)
	for _, tc := range []struct{ name, key, want string }{
		{name: "toggle", key: "ctrl+o", want: "horizontal, the preview first"},
		{name: "cycle", key: "ctrl+l", want: "vertical, the preview first"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, block := e.session(t, "off-"+tc.name, "/bin/bash", "--norc", "--noprofile")
			e.waitFor(t, block, "$")
			picker := e.openPicker(t, block, "rexide_files", map[string]any{"layout": map[string]any{"preview": false}})
			e.waitPreviews(t, session, 0)
			e.typeQuery(t, picker, "notes", "docs/My Notes.md")
			e.r(t, "send-key", "-b", picker, tc.key)
			preview := e.waitPreviews(t, session, 1)[0]
			e.resize(t, preview)
			e.waitFor(t, preview, "line two here")
			e.waitFocus(t, session, picker)
			if got := e.paneOrder(t, session, picker, preview); got != tc.want {
				t.Fatalf("panes: %q, want %q", got, tc.want)
			}
			// Hiding and showing it quickly must not close the picker.
			e.r(t, "send-key", "-b", picker, "ctrl+o", "ctrl+o")
			e.gone(t, session, preview)
			preview = e.waitPreviews(t, session, 1)[0]
			e.r(t, "send-key", "-b", picker, "enter")
			e.gone(t, session, picker)
			e.gone(t, session, preview)
		})
	}
}

// TestPreviewBlock uses the preview from the command line, without a picker.
func TestPreviewBlock(t *testing.T) {
	t.Parallel()
	e := start(t)
	session, block := e.session(t, "preview", "/bin/bash", "--norc", "--noprofile")
	e.waitFor(t, block, "$")
	arg := func(v map[string]any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	notes := filepath.Join(e.work, "docs", "My Notes.md")
	e.r(t, "block", "new", "-s", session, "-b", block, previewFlavor, arg(map[string]any{"path": notes, "line": 2}))
	preview := e.waitPreviews(t, session, 1)[0]
	e.resize(t, preview)
	e.waitFor(t, preview, "2 line two here")

	e.r(t, "block", "call", "-b", preview, "show", arg(map[string]any{"path": "a.txt", "directory": e.work}))
	e.waitFor(t, preview, "2 alpha two")
	e.r(t, "block", "call", "-b", preview, "show", arg(map[string]any{"text": "made by a script", "title": "Report"}))
	e.waitFor(t, preview, "made by a script")
	deadline := time.Now().Add(wait)
	for !strings.Contains(e.r(t, "block", "ls", "-s", session), "Report") {
		if time.Now().After(deadline) {
			t.Fatalf("the pane isn't named after what it shows:\n%s", e.r(t, "block", "ls", "-s", session))
		}
		time.Sleep(50 * time.Millisecond)
	}
	// It has no partner, so a picker that opens and closes leaves it open.
	picker, own := e.openPanes(t, block, nil)
	e.r(t, "send-key", "-b", picker, "escape")
	e.gone(t, session, own)
	e.waitFor(t, preview, "made by a script")
}
