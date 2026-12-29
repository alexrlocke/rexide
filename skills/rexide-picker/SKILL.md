---
name: rexide-picker
description: Set up, check and use rexide's fuzzy picker in Rex. Use when the user asks to install or configure the picker, when Ctrl+Alt+F or another picker key does nothing, when picked files land in the wrong form (for example @path in Claude Code or a quoted path in a shell), or when a script or agent should let the user choose files, lines or items (`rexide pick`).
---

# rexide picker

rexide is a fuzzy picker for Rex. It opens over the focused block, lists
files, grep matches, buffers or any list, and hands the choice to the
program in that block in its own form: `@path` for Claude Code, a quoted
path for a shell; in Neovim, Vim and neorex it opens the file through the
editor's plugin, never by typing keys.

## Check it first

Run `rexide doctor` in the Rex block where the picker misbehaves. It
checks the binary, the server, rg and bat, the Rex config, which app
adapter that block gets, and whether an editor is registered for it. Each
line that isn't ✓ says what to run.

- `✗ config`: run `rexide setup`, then `rex config reload`.
- `✗ block … rexide_picker_adapter`: the config isn't loaded, or is an
  older rexide's: `rexide setup`, then `rex config reload`.
- The picker says `needs Rex server 1.1.0-preview.2 or later`: the Rex
  server is too old for Lua blocks. Tell the user; don't try to work
  around it.
- `! server … runs X, this is Y`: an older server; the picker replaces it
  on its next open, or `rexide serve --replace`.
- `! rg` / `! bat`: install them for speed, .gitignore and colours.

Don't run `rex config check` to test the config: it runs the config's side
effects. `rex config reload` is the way to load it.

## Set it up

`rexide setup` writes a block between `-- >>> rexide` and `-- <<< rexide`
in `~/.config/rex/init.lua` (keeping a `.bak`). `rexide setup --print` shows
the block without writing it.

The first time it runs in a terminal, it asks which coding agent and editor Ctrl+Y
should open. To skip the questions, use `--agent claude` and `--editor nvim`.

If the user hasn't edited the block, later runs update it and keep the agent and the
editor. If they have, setup doesn't change the block, and lists the lines to change.
Edit those lines in the block yourself.

Keys: Ctrl+Alt+F files, Ctrl+Alt+G live grep, Ctrl+Alt+B buffers,
Ctrl+Alt+C changed files (git status), Ctrl+Alt+R resume. In the picker,
`?` lists every key. Ctrl+Y changes where Enter sends a file: the app under the
picker, an editor or a coding agent. Ctrl+O shows or hides the preview, and Ctrl+L
moves it to another side.

Two actions have no key by default: `toggle_follow` follows symbolic links, and
`toggle_maximize` makes the picker fill the window. Bind them with
`keys = { ["ctrl+z"] = "toggle_maximize" }`.

Options go in `setup` in init.lua (see docs/configure.md, and
docs/editors.md for editors and coding agents):

```lua
require("rexide.picker").setup({
  bin = "/path/to/rexide",
  layout = {
    input = "bottom",                     -- "top" (default) or "bottom"
    preview = "right",                    -- "right", "bottom", "left", "top", or false for none
    width = 0.7, height = 0.7,            -- fractions of the window, or numbers of cells
    preview_size = 0.5,                   -- the fraction that the preview takes
  },
  formatters = { file = { filename_first = true } },
  editor = { "neorex", "+{line}", "{path}" }, -- the new editor that Ctrl+Y offers (default: $VISUAL, then $EDITOR)
  agent = { "claude", "--prefill", "{prompt}" }, -- the new agent that Ctrl+Y offers (default: none)
  hidden = true,                          -- list dot files
  keys = { ["ctrl+z"] = "toggle_maximize" },
  bind = { files = "ctrl+p" },
  sources = { todo = { extends = "grep", search = "TODO|FIXME" } },
  adapters = { claude = { enter = { file = { submit = "@{relpath|cc} " } } } },
})
```

Each source gets an action `rexide_<name>`, for the palette and `rex do`.
Bind keys through `bind`, which binds functions: a key bound to an action's
name does nothing from a Mac or Windows app on another machine (it runs
actions from its own bundled server's config), while a key bound to a
function is sent to the server that owns the pane. If a picker key does
nothing from a laptop but `rex do rexide_files` works, that's the cause:
check `rex keymap` on the server shows the key as `client.key.forward`.

## Let the user choose, from a script or an agent

`rexide pick` opens the picker over the current block (`$REX_BLOCK`) and
prints the choice, one per line. It exits 130 if the user cancels.

```sh
rexide pick files                     # paths, relative to here
rexide pick grep --query TODO         # path:line for each match
printf 'staging\nproduction\n' | rexide pick - --title Deploy   # any lines
git branch --format='%(refname:short)' | rexide pick -
rexide pick - --as jsonl --json < items.jsonl   # {"text", "path", "line", "data"} in, JSON out
```

Use it to ask the user to choose files or one of several options instead of
guessing. It needs a Rex block: outside one it says so.

## Show something to the user

To show a file or some text in a pane next to the terminal, use the preview block.
Call `show` to change what it shows (see docs/preview.md):

```sh
block=$(rex block new --focus=false dev.rexide.preview '{"path": "/abs/file.go", "line": 42}')
rex block call -b "$block" show '{"text": "All tests passed", "title": "Tests"}'
```

## Editors

- **Neovim and neorex:** put `share/rexide/nvim` on the runtimepath and call
  `require("rexide").setup()`. This needs a neorex release after 0.3.3, which
  sets `vim.g.neorex_panes`.
- **Vim 9:** put `share/rexide/vim` on the runtimepath.

Files picked over the editor then open in it: Enter edits, Ctrl+S and Ctrl+V
split, Ctrl+T opens a tab and Ctrl+Q fills the quickfix list. In neorex they
open in the window of the pane picked over. The buffers picker (Ctrl+Alt+B)
lists the editor's buffers. The footer says
`⏎ open → Neovim` (or Vim, neorex) when it's registered; if it says
`open → Neovim` with a note that it "isn't registered", the plugin isn't
loaded. Pickers open with Rex's keys; the plugins only receive.

rexide has no Emacs plugin, so Enter does nothing over Emacs.

### Open in an editor from another app

The user can also open files in an editor from another app, such as Claude
Code. They press Ctrl+Y in the picker until the footer names the editor, then
Enter.

- `open → new nvim` starts a new editor. It runs the `editor` option from
  `setup`, or `$VISUAL` or `$EDITOR` from the user's shell.
- `open → neorex (folder)` uses a running editor. `open → running editor (3)…`
  lists several to choose from.

If it doesn't work:

- The footer says `no editor`: set the `editor` option.
- A running editor isn't offered: it must be Neovim or neorex, in the same Rex
  session, with the plugin loaded. Run `rexide doctor` in its block to check.
- The file opens, but the Rex app stays on the old tab: the user must turn on
  Remote Control in the app's settings.
- The picker says that the editor `is suspended`: run `fg` in its pane.
- neorex says that it `is too old`: update it to a release after 0.3.3.

### Send to a coding agent from another app

The user can also send files to a coding agent from another app. They press Ctrl+Y in
the picker until the footer names the agent, then Enter.

- `@path → Claude Code (folder)` adds the path to the prompt of a running agent.
  `send → running agent (3)…` lists several to choose from.
- `@path → new Claude Code` starts a new agent with the path in its prompt.

If it doesn't work:

- A running agent isn't offered: it must be in the same Rex session, in the
  foreground of its pane, and have an adapter with `agent = true`. Claude Code, codex
  and other common agents have one.
- A new agent isn't offered: set the `agent` option.
- A new agent starts with an empty prompt: add `{prompt}` to the `agent` option.
- The picker says that the agent `is waiting for an answer`: answer it in its pane.
- The picker says that `rexide has changed`: run `rex config reload`.
