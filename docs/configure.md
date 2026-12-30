# Configuring rexide

Everything goes in Rex's `init.lua`, in `setup`:

```lua
local pick = require("rexide.picker")
pick.setup({
  bin = "/path/to/rexide",
  layout = { input = "bottom", preview = "right" },
  matcher = { frecency = true, filename_bonus = true, smartcase = true },
  formatters = { file = { filename_first = true, truncate = "left" } },
  hidden = false, ignored = false, follow = false,
  editor = { "neorex", "+{line}", "{path}" },   -- the new editor that Ctrl+Y offers
  agent = { "claude", "--prefill", "{prompt}" },  -- the new agent that Ctrl+Y offers
  keys = { ["ctrl+e"] = "insert_plain", ["ctrl+t"] = false },
  bind = { files = "ctrl+p", grep = "ctrl+/" },   -- or false for no keys
  theme = { match = { fg = 5, bold = true } },
})
```

Run `rex config reload` after you change it. The [`editor`](editors.md#the-editor-option)
and [`agent`](editors.md#the-agent-option) options have their own guide. The other
options are described below, and in the comment on `setup` in
`lua/rexide/picker/init.lua`.

## The setup command

`rexide setup` adds rexide to Rex's `init.lua`. It writes a block between two marker
comments, and leaves the rest of the file alone. If the file already exists, setup
saves a copy of it as `init.lua.bak` first.

The first time you run it in a terminal, it asks which coding agent and editor
[Ctrl+Y](editors.md) should open. It lists the ones that you have installed.

| Flag | Description |
| --- | --- |
| `--agent claude` | Sets the [`agent` option](editors.md#the-agent-option) for Claude Code, the only agent that setup supports |
| `--editor NAME` | Sets the [`editor` option](editors.md#the-editor-option), such as `nvim` |
| `--print` | Prints the block, and doesn't change the file |
| `--config FILE` | Changes this file, and not the default one |
| `--bin FILE`, `--lua DIR` | Set where rexide's binary and Lua files are |

If you use `--agent` or `--editor`, setup doesn't ask any questions.

### Run setup again

You can run `rexide setup` again at any time, for example after you move rexide:

- If you haven't edited the block, setup updates it. It keeps the agent and the editor
  that you chose, unless you use a flag to change them.
- If you have edited the block, setup doesn't change it. It lists any lines that you
  need to change yourself.

To start again, delete the block and run `rexide setup`.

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
  ["ctrl+e"] = "toggle_follow",
  ["ctrl+z"] = "toggle_maximize",
  ["ctrl+t"] = false,
},
```

The first two actions in this example have no key by default. They follow
symbolic links and make the picker fill the window. To see all the current keys,
press `?` in a picker while the query is empty.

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

## Layout

The picker has an input, a list and a preview. The preview is a pane of its own,
next to the picker. Use `layout` to choose where they go:

```lua
layout = {
  input = "bottom",
  preview = "left",
},
```

| Option | Values | Default |
| --- | --- | --- |
| `input` | `"top"` or `"bottom"` | `"top"` |
| `preview` | `"right"`, `"bottom"`, `"left"`, `"top"`, `true` or `false` | `"right"`, or `"bottom"` in a window with fewer than 120 columns |
| `width` | A [size](#size) | Depends on `preview` |
| `height` | A [size](#size) | Depends on `preview` |
| `preview_size` | A fraction, such as `0.4` | Depends on `preview` |

### Input

With `input = "top"`, the best match is at the top of the list, just below the
input. The next matches go down from there.

With `input = "bottom"`, the best match is at the bottom of the list, just above
the input. The next matches go up from there.

The Up and Down keys always move in the direction that they point. Tab selects the
current item and goes to the next match.

### Preview

Set `preview` to the side of the picker that the preview should be on. Set it to
`false` to open the picker without the preview.

These keys change the preview while the picker is open:

| Key | What it does |
| --- | --- |
| Ctrl+O | Shows or hides the preview |
| Ctrl+L | Moves the preview to the next side: right, bottom, left, then top |
| Ctrl+F, Ctrl+B | Scrolls the preview down or up |

When the preview has the focus, you can also scroll it with the arrow keys, Page
Up, Page Down, Home and End. Press Esc to go back to the picker, or just start
typing.

If you close the preview's pane, the picker stays open. If you close the picker,
the preview closes too.

You can also use the preview without the picker. See
[The preview block](preview.md).

### Size

`width` and `height` set the size of the picker and the preview together. A number
up to 1 is a fraction of the window, so `0.5` is half and `1` is all of it. A
larger number is a number of cells.

`preview_size` is the fraction of that space that the preview takes.

The default sizes depend on where the preview is:

| Preview | `width` | `height` | `preview_size` |
| --- | --- | --- | --- |
| On the left or right | 0.8 | 0.8 | 2/3 |
| At the top or bottom | 0.5 | 0.8 | 0.6 |

In a small window, rexide makes the picker larger than these fractions so that you
can still read it. With the preview on the left or right, the picker is at most 150
columns wide, unless you set `width`.

### Layout of a source

A [source](#sources) can have its own `layout`. It only needs the options that
differ from the ones in `setup`.

Lists that are usually short, which are `buffers` and `pick.select`, open small and
without a preview. This example opens `buffers` with a preview, and makes it
larger:

```lua
sources = {
  buffers = { layout = { preview = true, height = 0.7 } },
},
```

`preview = true` shows the preview without changing the side that it is on.

## File paths

`formatters.file` sets how files look in the list. To show the full path, with
the folders dimmed and the middle of a long path collapsed:

```lua
formatters = { file = { filename_first = false, truncate = "center" } },
```

| Option | Default | Does |
| --- | --- | --- |
| `filename_first` | `false` | `true` shows `main.go src/app` instead of `src/app/main.go` |
| `truncate` | `"left"` | Which part of a path to cut when it doesn't fit |
| `icons` | `false` | Shows an icon for the file type. Needs a Nerd Font |

`truncate` can be:

| Value | A long path looks like |
| --- | --- |
| `"left"` | `…/name/main.go` |
| `"center"` | `very/…/name/main.go` |
| `"right"` | `very/long/direc…` |

To change the colour of the folders, set the `dir` style in [`theme`](#colours).

## Colours

By default, the picker and its previews use the colours of your Rex theme. Use
`theme` to change individual styles:

```lua
theme = {
  match = { fg = 5, bold = true },
  selected = { bg = { light = 254, dark = 238 } },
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
| `marked` | The marker beside selected items |
| `prompt`, `counter`, `hint`, `notice` | The prompt, the number of matches, what Enter does and short messages |
| `target` | What Enter does, after you change where the items go |
| `title` | The heading of the list of keys |
| `linenr`, `cursorline` | Line numbers and the highlighted line in the preview |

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

A source that gets its list from `items` or `fn` has no preview at first. Set
`preview = true` on the source to open it with one.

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

Ctrl+Y changes this:

- If you [open the item in an editor](editors.md#open-in-an-editor), rexide uses
  none of these.
- If you [send it to a coding agent](editors.md#send-to-a-coding-agent), rexide
  uses the adapter for that agent, and not the one for the app under the picker.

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

### Adapters for coding agents

Set `agent = true` in the adapter for a coding agent. When you pick over another
app, Ctrl+Y then offers to [send the file to that
agent](editors.md#send-to-a-coding-agent):

```lua
pick.adapter("my-agent", {
  title = "My Agent",
  match = { name = "my-agent" },
  agent = true,
  enter = {
    file = { insert = "{relpath} " },
    match = { insert = "{relpath}:{line} " },
  },
})
```

The picker shows the `title`, or the name of the process if you leave it out.

If you start a [new agent](editors.md#in-a-new-agent), its entries must use
`insert` or `submit`. In a new agent, both only fill in the prompt.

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
