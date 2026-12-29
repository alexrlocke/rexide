# Configuring rexide

Everything goes in Rex's `init.lua`, in `setup`:

```lua
local pick = require("rexide.picker")
pick.setup({
  bin = "/path/to/rexide",
  layout = { preset = "ivy" },     -- or a function({ cols, rows }) returning one
  matcher = { frecency = true, filename_bonus = true, smartcase = true },
  formatters = { file = { filename_first = true, truncate = "left" } },
  hidden = false, ignored = false, follow = false,
  editor = { "neorex", "+{line}", "{path}" },   -- the new editor that Ctrl+Y offers
  keys = { ["ctrl+e"] = "insert_plain", ["ctrl+t"] = false },
  bind = { files = "ctrl+p", grep = "ctrl+/" },   -- or false for no keys
  theme = { match = { fg = "#e5c07b", bold = true } },
})
```

Run `rex config reload` after you change it. For `editor`, see
[docs/editors.md](editors.md#the-editor-option). The other options are described
below, and in the comment on `setup` in `lua/rexide/picker/init.lua`.

## Keys

`bind` sets the keys that open pickers, and `keys` sets the keys inside them.
These actions have no key by default:

```lua
require("rexide.picker").setup({
  keys = {
    ["ctrl+e"] = "toggle_follow",
    ["ctrl+z"] = "toggle_maximize",
    ["ctrl+l"] = "cycle_layout",
  },
})
```

### Keys from another machine

`bind` binds each key to a Lua function, not to the action's name. The Rex app on a Mac or Windows runs actions from its
own bundled server's config, even over a pane on a remote host; but it
sends a key bound to a function to the server that owns the pane. So the
keys work from a laptop's app over panes on the machine rexide runs on, with
nothing to set up on the laptop. Binding a key yourself with
`rex.bind(key, "rexide_files")` works only from an app on the same machine;
from elsewhere, bind a function:
`rex.bind(key, function(ctx) pick.open("files", ctx, {}) return true end)`.
A shortcut set in the app itself still wins over the config.

## Layouts

The presets are `default` (list and preview side by side, the default at 120 columns or more), `vertical` (the default below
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

Boxes and windows take these options:

- `border`: `true` or `rounded`, `single`, `double`, `bold`, `solid` (a
  frame of blank cells in the `solid` colour), `shadow` (half blocks to the
  right and below), `top`, `bottom`, `left`, `right`, `top_bottom`, `hpad`,
  `vpad` or `none`;
- `title` and `title_pos`, `footer` and `footer_pos` (`left`, `center`,
  `right`), with the tokens `{title}`, `{live}`, `{flags}`, `{layout}` (the
  preset's name), `{preview}` and `{preview:Fallback}`;
- `width`, `height`, `min_width`, `max_width`, `min_height`, `max_height`,
  `row`, `col` and `position`;
- on a preset: `hidden`, `reverse` and `fullscreen` (the whole window).

The `cycle_layout` action, which has no key by default, moves to the next preset
of `layouts` (by default `default`, `vertical`, `ivy`, `telescope`, `dropdown`,
`vscode`, `sidebar`). A floating picker changes where it is. A change to or from
a split opens the picker again, with its query, except for a `rexide pick` waiting on it.
`backdrop` and `auto_hide` are accepted and do nothing: a Rex layer can't
dim what's under it, and the picker's input never loses the keyboard.

## Sources

Add your own; each gets an action `rexide_<name>`.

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

## Adapters

rexide decides where Enter sends your choice in this order:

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

Adapters don't apply when you [choose an editor](editors.md#open-in-an-editor) with
Ctrl+Y.

`match` compares the block's foreground process (`name`, `argv0`, `path`,
`invoked_path`, `cwd`): keys are ANDed, a list means any of them, a value
ending in `.` is a prefix, or give a function. An entry is one of
`insert`, `submit`, `open` (in an editor) or `run` (a function), for each
kind of item: `file`, `match` (a grep hit), `range`, `item`, or `any`.
Templates fill in `{path}`, `{relpath}`, `{abspath}`, `{name}`, `{line}`,
`{end_line}`, `{col}`, `{text}` and `{loc}` (`path#L12`), with filters:
`|sh`, `|fish`, `|cc` (Claude Code's quoting), `|q`, `|uri`, `|name`,
`|dir`, `|upper`, `|lower`. Several items are joined with `join` (default
a space). Nothing types keystrokes into an editor: editors open files
through their plugin. `setup({ adapters = { name = opts } })` does the
same as `pick.adapter`.

If you add an adapter for an editor, set `editor = true` so that rexide never
types into it. If the editor has no rexide plugin, also set `plugin = false`. The
picker then says that it can't open files there:

```lua
pick.adapter("helix", {
  title = "Helix",
  match = { name = { "hx", "helix" } },
  editor = true,
  plugin = false,
  enter = { any = { open = true } },
})
```
