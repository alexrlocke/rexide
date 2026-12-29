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
  theme = { match = { fg = 5, bold = true } },
})
```

Run `rex config reload` after you change it. For `editor`, see
[docs/editors.md](editors.md#the-editor-option). The other options are described
below, and in the comment on `setup` in `lua/rexide/picker/init.lua`.

## Keys

There are two sets of keys. `bind` sets the keys that open a picker, and `keys`
sets the keys that work inside one.

### Keys that open a picker

Each entry in `bind` is the name of a [source](#sources) and its key. Use
`resume` for the key that opens the last picker again:

```lua
bind = { files = "ctrl+p", grep = "ctrl+/", resume = "ctrl+alt+r" },
```

Your table replaces all the default keys, so include every key that you want to
use. Set `bind = false` to have none.

### Keys inside the picker

Each entry in `keys` is a key and the action that it runs. Your entries are added
to the default keys. Set a key to `false` to remove it:

```lua
keys = {
  ["ctrl+l"] = "cycle_layout",
  ["ctrl+e"] = "toggle_follow",
  ["ctrl+z"] = "toggle_maximize",
  ["ctrl+t"] = false,
},
```

The first three actions in this example have no key by default. They switch the
layout, follow symbolic links and make the picker fill the window. To see all the
current keys, press `?` in a picker while the query is empty.

### Use the keys from another machine

The keys in `bind` also work when you use the Rex app to connect to another
machine. You only need to set up rexide on the machine that you connect to.

This works because `bind` binds each key to a function. Rex runs a function on
the machine that owns the pane, but runs a named action on the machine that the
app is on. If you bind a key yourself, use a function too:

```lua
rex.bind("ctrl+alt+t", function(ctx)
  pick.open("todo", ctx)
  return true
end)
```

A shortcut that you set in the Rex app takes priority over these keys.

## Layouts

A layout sets where the picker opens and how its windows are arranged. Set
`layout` to the name of a preset, or to a table that changes one:

```lua
layout = {
  preset = "default",
  layout = { width = 0.9, height = 0.9 },
},
```

If you don't set a layout, rexide uses `default` when the window is at least 120
columns wide, and `vertical` when it is narrower.

### Presets

| Preset | Description |
| --- | --- |
| `default` | The list and the preview, side by side |
| `vertical` | The list above the preview |
| `rex` | The list and the preview on two shaded cards, to match the Rex app |
| `telescope` | The list and the preview side by side, with the input at the bottom |
| `vscode` | A list at the top of the window, with the preview hidden |
| `select` | A small list in the middle of the window, with the preview hidden |
| `dropdown` | The preview above the list, near the top of the window |
| `ivy`, `bottom` | The full width of the window, at the bottom |
| `top` | The full width of the window, at the top |
| `ivy_split` | Like `ivy`, in a split below the current block |
| `sidebar`, `left` | A narrow split on the left |
| `right` | A narrow split on the right |

The presets that open as a split take space beside the current block. The others
float over the window.

### Switch layouts

The `cycle_layout` action moves to the next preset in `layouts`. It has no key
by default, so [add one](#keys-inside-the-picker) to use it.

```lua
layouts = { "default", "ivy", "rex" },
```

By default, `layouts` is `default`, `vertical`, `ivy`, `telescope`, `dropdown`,
`vscode`, `sidebar` and `rex`.

A floating picker changes in place. To change to or from a split, the picker
closes and opens again with the same query. A picker that was opened by
`rexide pick` can't do this, so it only changes between floating layouts.

### Create a preset

Add your own presets to `presets`. A layout is a tree of boxes. Each box arranges
its children in a row (`horizontal`) or a column (`vertical`). A child is another
box or one of these windows:

| Window | Shows |
| --- | --- |
| `input` | The query |
| `list` | The items |
| `preview` | A preview of the current item |
| `status` | What Enter does, some useful keys and the number of matches |

The `status` window is optional. Without it, the input also shows what Enter does
and the number of matches.

This preset puts two cards side by side, with a status line below the list:

```lua
presets = {
  cards = {
    flat = true,
    prompt = "❯ ",
    layout = {
      box = "horizontal", width = 0.8, height = 0.8, gap = 2,
      { box = "vertical", border = "pad", fill = "card",
        { win = "input", height = 2 },
        { win = "list" },
        { win = "status", height = 1 },
      },
      { win = "preview", width = 0.5, border = "pad", fill = "card", header = "{preview}" },
    },
  },
},
layout = "cards",
```

These options go on the preset itself, next to `layout`:

| Option | Description |
| --- | --- |
| `preset` | The name of a preset to start from |
| `hidden` | A list of windows to hide at first, such as `{ "preview" }` |
| `reverse` | Set to `true` to list the items from the bottom up |
| `fullscreen` | Set to `true` to fill the whole window |
| `flat` | Set to `true` for a simpler look. The current row has a highlight but no marker, and the empty input shows the title. |
| `prompt` | The text before the input. The `prompt` option of `setup` or of a source overrides it. |

These options go on a box or a window:

| Option | Description |
| --- | --- |
| `width`, `height` | The size. A number below 1 is a fraction of the available space, and 1 or more is a number of cells. Use 0, or leave it out, to fill the space. |
| `border` | The [border](#borders) |
| `title`, `footer` | Text on the top or bottom border |
| `title_pos`, `footer_pos` | Where that text goes: `left`, `center` or `right` |
| `fill` | The name of a [style](#colours) whose background fills the box, such as `card` |
| `gap` | The number of blank cells between the children of a box |
| `header` | A heading inside the `preview` window, above its text |

These options go only on the outermost box:

| Option | Description |
| --- | --- |
| `min_width`, `max_width`, `min_height`, `max_height` | Limits on the size, in cells |
| `row`, `col` | The position of a floating picker. The picker is centred by default. A number below 1 is a fraction of the window, and -1 is the bottom or right edge. |
| `position` | Opens the picker as a split: `left`, `right`, `top` or `bottom` |

A `title`, `footer` or `header` can contain these tokens:

| Token | Replaced by |
| --- | --- |
| `{title}` | The title of the picker |
| `{live}` | `live`, when a live search is on |
| `{flags}` | The options that are on, such as `hidden`, and the number of selected items |
| `{layout}` | The name of the preset |
| `{preview}` | The title of the preview |
| `{preview:Text}` | The title of the preview, or `Text` if there is none |

rexide also accepts the snacks.nvim options `backdrop` and `auto_hide`, but they
have no effect.

### Borders

| Border | Draws |
| --- | --- |
| `true` or `rounded` | A line with rounded corners |
| `single`, `double`, `bold` | A line in that style |
| `top`, `bottom`, `left`, `right` | A line on one side |
| `top_bottom` | A line at the top and the bottom |
| `solid` | A frame in the background colour of the `solid` style |
| `shadow` | A shadow on the right and at the bottom |
| `pad` | Blank space on all sides |
| `hpad` | Blank space on the left and right |
| `vpad` | Blank space at the top and bottom |
| `none` | Nothing (the default) |

## Colours

By default, the picker and its previews use the colours of your Rex theme. Use
`theme` to change individual styles:

```lua
theme = {
  match = { fg = 5, bold = true },
  selected = { bg = { light = 254, dark = 238 } },
  card = { bg = "#21222c" },
},
```

A style can have a text colour (`fg`), a background colour (`bg`), `bold`, `dim`
and `italic`. Your style replaces the whole default style. For example, `match`
is bold by default, so include `bold = true` to keep it bold.

A colour can be any of these:

- A number from 0 to 255, for a colour in the terminal's palette. Your Rex theme
  sets these colours.
- A name, such as `"red"`.
- A hex colour, such as `"#21222c"`.
- A table with a colour for light themes and one for dark themes, such as
  `{ light = 254, dark = 238 }`.

These are the styles:

| Style | Used for |
| --- | --- |
| `match` | The letters that match the query |
| `file`, `dir` | File names and their folders |
| `line` | Line numbers in the list |
| `icon` | File icons |
| `added`, `modified`, `deleted`, `untracked` | Git status |
| `dim` | Less important text |
| `selected` | The current row |
| `cursor` | The marker beside the current row |
| `marked` | The marker beside selected items |
| `prompt`, `counter`, `hint`, `notice` | The prompt, the number of matches, what Enter does and short messages |
| `border`, `title`, `footer` | Borders and the text on them |
| `solid`, `shadow` | The `solid` and `shadow` borders |
| `card` | The background of the cards in the `rex` layout |
| `header` | The heading inside the preview |
| `linenr`, `cursorline` | Line numbers and the highlighted line in the preview |

In a dark theme, `card` uses the palette's black. If that is also the background
of your theme, the cards don't stand out. Set `card` to another colour to fix
this.

## Sources

A source is a list to pick from. The built-in sources are `files`, `grep`,
`buffers`, `recent` and `git_status`. Use `pick.source` to add your own:

```lua
-- Search for a fixed pattern.
pick.source("todo", { extends = "grep", search = "TODO|FIXME", title = "Todo" })

-- List the files that a command prints.
pick.source("notes", {
  cmd = { "fd", "-e", "md" },
  root = "~/notes",
  as = "file",
})

-- List git branches. Enter inserts a command that switches to the chosen one.
pick.source("branches", {
  cmd = { "git", "branch", "--format=%(refname:short)" },
  confirm = { insert = "git switch {text|sh}" },
})
```

Each source gets a Rex action called `rexide_<name>`, such as `rexide_todo`. You
can also give it a key in [`bind`](#keys-that-open-a-picker). A name can contain
letters, digits and underscores. If you use the name of a built-in source, your
options change that source.

These options set what a source lists:

| Option | Description |
| --- | --- |
| `extends` | The name of a source to start from |
| `cmd` | A command that prints one item on each line, as a list of arguments |
| `as` | What the lines of `cmd` are: `item` for plain text (the default), `file` for paths, `grep` for `path:line:col:text`, or `jsonl` for a JSON object on each line |
| `items` | A list of items. Each one is a string, or a table with fields such as `text`, `path` and `line`. |
| `fn` | A function that returns a list of items. It runs each time the picker opens. |
| `root` | The directory to list files in, or to run `cmd` in |
| `search` | A fixed pattern for `grep`. What you type then filters the matches. |
| `live` | For `grep`, whether to search for what you type. The default is `true`, unless `search` is set. |
| `regex` | For `grep`, whether the pattern is a regular expression. The default is `true`. |

These options set what happens when you choose an item:

| Option | Description |
| --- | --- |
| `confirm` | What Enter does. It is an [adapter entry](#adapters), as in the example above, or a function. |
| `actions` | Your own actions, as a table of names and functions. Use the names in `keys`. |

The functions in `confirm` and `actions` receive the list of chosen items and the
origin, which describes the block under the picker. For example, `origin.block`
is its ID and `origin.cwd` is its working directory.

A source also accepts `title`, `layout`, `prompt`, `keys`, `matcher`,
`formatters`, `hidden`, `ignored` and `follow`. Apart from `title`, these are the
same as in `setup`, but apply only to this source.

### Pick from a list once

To ask for a choice in your own Rex action or key, use `pick.select`. It doesn't
add a source:

```lua
rex.bind("ctrl+alt+d", function(ctx)
  pick.select(ctx, { "staging", "production" }, { title = "Deploy to" }, function(item, origin)
    rex.block(origin.block):input({ parts = { { paste = "deploy " .. item.text } } })
  end)
  return true
end)
```

The function runs only if you choose an item. If you select several, its third
argument is the list of all of them.

## Adapters

An adapter sets what Enter does in an app. For example, the adapter for Claude
Code inserts a file as `@path`, and the ones for shells quote the path. rexide
finds the adapter from the process that runs in the block.

Use `pick.adapter` to add one:

```lua
pick.adapter("lazygit", {
  match = { name = "lazygit" },
  enter = { any = { insert = "{relpath}" } },
})
```

To change a built-in adapter, use its name. You only need to give the options
that you want to change:

```lua
pick.adapter("claude", {
  enter = { file = { submit = "@{relpath|cc} " } },
})
```

The built-in adapters are `claude`, `agent` (for other coding agents), `fish`,
`zsh`, `bash`, `nvim`, `vim`, `emacs`, `ssh`, `tmux` and `default`.

You can also set adapters in `setup`, with `adapters = { name = options }`.

### When adapters apply

When you press Enter, rexide uses the first of these that applies:

1. The `confirm` option of the source.
2. The rexide plugin for Neovim or Vim, if it is running in the block.
3. The adapter that matches the process in the block. Your adapters are checked
   before the built-in ones.
4. The `default` adapter, which inserts the plain path.

If you press Ctrl+Y to [open the item in an
editor](editors.md#open-in-an-editor), rexide doesn't use any of these.

### Match a process

`match` is a table of fields to compare with the process in the foreground of
the block:

| Field | Description |
| --- | --- |
| `name` | The name of the process |
| `argv0` | The name that it was started with |
| `path` | The path of the program |
| `invoked_path` | The path that was used to start it |
| `cwd` | Its working directory |

All the fields in the table must match. To accept several values for a field,
use a list, such as `name = { "hx", "helix" }`. For the fields that hold a path,
you can give only the last part of it.

For anything else, set `match` to a function. It receives the origin, which has
the same fields, and returns `true` if the adapter applies.

### Choose what Enter does

`enter` has an entry for each kind of item:

| Kind | Used for |
| --- | --- |
| `file` | A file |
| `match` | A line in a file, such as a grep match |
| `range` | A range of lines in a file |
| `item` | Any other text |
| `any` | Every kind that has no entry of its own |

Each entry does one of these things:

| Entry | What it does |
| --- | --- |
| `insert` | Inserts text, which is a [template](#templates) |
| `submit` | Inserts text, and then presses Enter |
| `open` | Set to `true` to open the file |
| `run` | Calls a function with the chosen items and the origin |

If you select several items, `insert` and `submit` put a space between them. To
use something else, add `join` to the entry, such as
`{ insert = "{relpath}", join = "," }`.

### Templates

A template is text with fields in braces:

| Field | Replaced by |
| --- | --- |
| `{path}` | The path as it is in the list |
| `{relpath}` | The path relative to the working directory of the app |
| `{abspath}` | The absolute path |
| `{name}` | The file name |
| `{line}`, `{end_line}`, `{col}` | The line, the last line of a range, and the column |
| `{loc}` | The relative path and the line, such as `main.go#L12` |
| `{text}` | The text of the item |

To change a value, add a filter after the field, as in `{relpath|sh}`. You can
use several, as in `{path|dir|sh}`.

| Filter | Result |
| --- | --- |
| `sh`, `fish` | Quoted for a POSIX shell, or for fish |
| `cc` | Quoted for Claude Code |
| `q` | In double quotes, if it contains a space |
| `uri` | A `file://` address. Use it with `{abspath}`. |
| `name`, `dir` | The last part of a path, or the folder that contains it |
| `upper`, `lower` | In upper case or lower case |

### Adapters for editors

rexide never types into an editor, because the editor could read the text as
commands. It opens files through a [plugin](editors.md#set-up-the-plugins)
instead.

If you add an adapter for an editor, set `editor = true`. If rexide has no plugin
for that editor, also set `plugin = false`. The picker then says that it can't
open files there:

```lua
pick.adapter("helix", {
  title = "Helix",
  match = { name = { "hx", "helix" } },
  editor = true,
  plugin = false,
  enter = { any = { open = true } },
})
```
