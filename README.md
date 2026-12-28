# rexide

A fast & configurable picker built for Rex. Built to be a high-quality primitive
that any terminal app can benefit from.

The action taken varies depending on the context where the picker is run.

| In the block | Enter does |
| --- | --- |
| Claude Code | inserts `@path`, `@path#L12`, `@"My Notes.md#L3-9"` |
| codex, gemini, … | inserts `path`, `path:12` |
| bash, zsh, fish | inserts the path quoted for that shell |
| Neovim, Vim, neorex | opens it through the editor's plugin |
| ssh, tmux, anything else | inserts the plain path |

The layouts and many option names are modelled on
[snacks.nvim's picker](https://github.com/folke/snacks.nvim/blob/main/docs/picker.md),
so they'll feel familiar if you use it. The layout presets are adapted from
its own, under the Apache License 2.0
([licenses/snacks.nvim.txt](licenses/snacks.nvim.txt)). rexide is a separate
project and doesn't aim for compatibility.

The matching uses the [fzf](https://github.com/junegunn/fzf) Go engine, with 
bonuses for matches in the file name and frecency.

## Install

rexide needs a Rex server of 1.1.0-preview.2 or later, to support custom lua blocks.

With Nix:

```sh
nix profile install github:alexrlocke/rexide
rexide setup        # writes the rexide block in ~/.config/rex/init.lua
rex config reload
rexide doctor       # in a Rex block: checks the lot, says what to fix
```

The package puts `rg` and `bat` on rexide's PATH. Elsewhere, build it with
`go build ./cmd/rexide` (Go 1.27) and install ripgrep and bat: without them
files come from `find`, grep from `grep -r`, and previews are plain text.
`rexide setup --lua DIR` points the config at the `lua` directory of a
checkout.

## Use

| Key | Picker |
| --- | --- |
| Ctrl+Alt+F | files under the block's working directory |
| Ctrl+Alt+G | live grep |
| Ctrl+Alt+B | the editor's buffers |
| Ctrl+Alt+C | changed files (git status) |
| Ctrl+Alt+R | the last picker again, with its query |

In the picker, `?` (with an empty query) lists every key. The main ones:

| Key | Does |
| --- | --- |
| Enter | what the app here takes: see the footer |
| Shift+Enter | insert the plain path |
| Tab, Shift+Tab | select and move; Enter acts on every selected item |
| Ctrl+A | select every match |
| Ctrl+S, Ctrl+V, Ctrl+T | open in a split, a vertical split, a tab (editors) |
| Ctrl+Q | quickfix list (editors), or insert every match |
| Ctrl+G | live grep ⇄ filter the matches |
| Ctrl+., Ctrl+X, Ctrl+R | hidden files, ignored files, regex |
| Ctrl+O | show or hide the preview |
| Ctrl+F, Ctrl+B | scroll the preview |
| Shift+Up, Shift+Down | earlier queries |

The following need to be manually assigned:

```lua
require("rexide.picker").setup({
  keys = {
    ["ctrl+y"] = "toggle_follow",
    ["ctrl+z"] = "toggle_maximize",
    ["ctrl+l"] = "cycle_layout",
  },
})
```

Search syntax is fzf's: `foo bar` (both), `'exact`, `^prefix`, `suffix$`,
`!not`, `a | b`. Lower case matches either case; an upper-case letter makes
the search case-sensitive.

### From scripts and agents

`rexide pick` opens a picker over the current block (`$REX_BLOCK`) and
prints the choice(s); exits 130 when cancelled.

```sh
vim "$(rexide pick files)"
printf 'staging\nproduction\n' | rexide pick - --title Deploy
rexide pick - --as jsonl --json < items.jsonl
```

`--as` says what stdin's lines are: `item` (text, the default), `file`,
`grep` (`path:line:col:text`) or `jsonl` (`{"text", "path", "line",
"end_line", "data"}`).

The Claude Code skill in `skills/rexide-picker` teaches agents to use it,
and to run `rexide doctor` when something's wrong.

### In Neovim, Vim and neorex

For Neovim, add `share/rexide/nvim` to the
runtimepath and call `setup`. Do the same if you use
[neorex](https://github.com/alexrlocke/neorex):

```lua
require("rexide").setup()
```

For Vim 9, add `share/rexide/vim` to the runtimepath. Either way the editor
registers with the rexide server for the block it draws in, so a file
picked over it opens in it (Enter edits, Ctrl+S and Ctrl+V split, Ctrl+T a
tab, Ctrl+Q the quickfix list), and the buffers picker lists its buffers.
The plugins only receive: open pickers with Rex's keys. They never start
the server; they connect when it runs, and again after its idle exit.

## Configure

Everything goes in Rex's `init.lua`, in `setup`:

```lua
local pick = require("rexide.picker")
pick.setup({
  bin = "/path/to/rexide",
  layout = { preset = "ivy" },     -- or a function({ cols, rows }) returning one
  matcher = { frecency = true, filename_bonus = true, smartcase = true },
  formatters = { file = { filename_first = true, truncate = "left" } },
  hidden = false, ignored = false, follow = false,
  keys = { ["ctrl+y"] = "insert_plain", ["ctrl+t"] = false },
  bind = { files = "ctrl+p", grep = "ctrl+/" },   -- or false for no keys
  theme = { match = { fg = "#e5c07b", bold = true } },
})
```

To use the keys from an app on another machine, see
[docs/configure.md](docs/configure.md#keys-from-another-machine).

**Layouts.** The presets are `default` (list and preview side by
side, the default at 120 columns or more), `vertical` (the default below
that), `vscode`, `telescope`, `select`, `dropdown`, `ivy`, `ivy_split`,
`sidebar`, `left`, `right`, `top` and `bottom`. Those with a `position`
open as a split beside the block; the rest float over the window. A layout
is a tree of boxes holding the windows `input`, `list` and `preview`:

```lua
layout = {
  preset = "default",
  layout = { width = 0.9, height = 0.9 }, -- override parts of a preset
},
presets = { mine = { layout = { box = "vertical", width = 0.6, { win = "input", height = 1, border = "bottom" }, { win = "list" } } } },
layouts = { "default", "ivy", "telescope", "sidebar" },   -- what cycle_layout steps through
```

The box, border and title options are in
[docs/configure.md](docs/configure.md#layouts).

**Sources.** Add your own; each gets an action `rexide_<name>`.

```lua
pick.source("todo", { extends = "grep", search = "TODO|FIXME", title = "Todo" })
pick.source("branches", { cmd = { "git", "branch", "--format=%(refname:short)" },
  confirm = function(items, origin) rex.block(origin.block):input({ parts = { { paste = "git switch " .. items[1].text } } }) end })
pick.source("notes", { cmd = { "fd", "-e", "md", ".", os.getenv("HOME") .. "/notes" }, as = "file" })
pick.source("projects", { fn = function(origin) return { "~/dev/a", "~/dev/b" } end })
```

A source takes `cmd` (its lines, `as` saying what they are), `items` or
`fn` (a list, made when the picker opens), `root`, `search` (grep's fixed
pattern), `live`, `hidden`, `ignored`, `follow`, `regex`, `layout`,
`title`, `formatters`, `keys`, `confirm` (a function, or an adapter entry)
and `actions` (`{ name = function(items, origin) }`, for keys to name).
`pick.select(ctx, items, opts, on_choice)` opens a one-off list from an
action.

**Adapters.** Where Enter goes:

1. an app registered for the block (a *receiver*: rexide's Neovim or Vim
   plugin) takes it, when it takes that kind of item;
2. else the adapter matched by the block's process formats it and says
   what to do;
3. else the default adapter inserts the plain path.

An adapter is matched by process, and says what each action does for an
app:

```lua
pick.adapter("claude", {                -- the same name changes a built-in
  enter = { file = { submit = "@{relpath|cc} " } },  -- submit: insert, then Enter
})
pick.adapter("lazygit", {
  match = { name = "lazygit" },
  enter = { any = { insert = "{relpath}" } },
})
```

The `match` fields, template fields and filters are in
[docs/configure.md](docs/configure.md#adapters).
