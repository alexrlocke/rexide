# Using rexide with editors

rexide works with editors in two ways:

- [Pick over an editor](#set-up-the-plugins), and the file opens in it. This
  needs a plugin.
- [Press Ctrl+Y](#open-in-an-editor) while picking over another app, such as
  Claude Code or a shell, to open the file in an editor instead.

## Set up the plugins

The plugins come with rexide, in `share/rexide`.

**Neovim and [neorex](https://github.com/alexrlocke/neorex):** add
`share/rexide/nvim` to the runtimepath and call `setup`. neorex needs a release
after 0.3.3.

```lua
vim.opt.runtimepath:append("/path/to/share/rexide/nvim")
require("rexide").setup()
```

**Vim 9:** add `share/rexide/vim` to the runtimepath.

When you pick a file over the editor, these keys open it there:

| Key | Does |
| --- | --- |
| Enter | opens it in the current window |
| Ctrl+S, Ctrl+V | opens it in a split or a vertical split |
| Ctrl+T | opens it in a tab |
| Ctrl+Q | sends every match to the quickfix list |

The buffers picker lists that editor's buffers.

The plugins only receive files. Open the picker with Rex's keys, as you do over
any other app. The plugins connect when rexide's server is running, and never
start it themselves.

rexide has no Emacs plugin, so picking over Emacs does nothing. You can still
open files in a [new Emacs](#in-a-new-editor).

## Open in an editor

By default, Enter sends your choice to the app under the picker. Press Ctrl+Y
to open it in an editor instead. Each press moves to the next option, and the
footer shows what Enter will do:

| Footer | What Enter does |
| --- | --- |
| `@path → Claude Code` | sends it to the app under the picker (the default) |
| `open → new neorex` | opens it in a new editor, beside the current pane |
| `open → neorex (rexide)` | opens it in the editor running in the `rexide` folder |
| `open → running editor (3)…` | lists the three running editors, so you can choose one |

This works for files and grep matches. The picker goes back to the default each
time you open it. `rexide pick` always prints the choice, so you can't change
where it goes.

If the editor is in another tab, rexide asks the Rex app to show that tab. The
app only allows this when its Remote Control setting is on.

### In a new editor

A new editor doesn't need a plugin. Set the command to run with the
[`editor` option](#the-editor-option). Without it, rexide uses `$VISUAL` or
`$EDITOR` from your shell.

The key you press decides where the editor opens:

| Key | Opens the editor |
| --- | --- |
| Enter, Ctrl+V | to the right |
| Ctrl+S | below |
| Ctrl+T | in a new tab |

The editor starts in the working directory of the pane you came from. If you
select several files, they all open in the same editor. When you quit the
editor, its pane closes and you return to where you were.

### In a running editor

rexide can open files in any Neovim or neorex that is running in the same Rex
session and has the [plugin](#set-up-the-plugins). Vim isn't offered here.

The file opens in the editor's current window, and the focus moves there. Ctrl+S,
Ctrl+V, Ctrl+T and Ctrl+Q do the same as when you pick over that editor. If the
editor is suspended or doesn't respond, the picker shows a message and stays
open.

## The editor option

The `editor` option sets the command for a new editor. It is a list with the
program and its arguments:

```lua
require("rexide.picker").setup({
  editor = { "neorex", "+{line}", "{path}" },
})
```

rexide fills in the same [template fields](configure.md#templates) that adapters
use:

- `{path}` is the absolute path of the file. Always give it an argument of its
  own. If you select several files, the rest are added after it.
- `{line}`, `{end_line}` and `{col}` come from the first file. If one of them has
  no value, rexide leaves out the whole argument. For example, `+{line}` is left
  out when you pick a file by name.

You can also set `editor` to a string, such as `"nvim -p"`. rexide then runs it
as `nvim -p +LINE FILE...`. Use a list if your editor doesn't accept `+LINE`.

If you don't set `editor`, rexide uses `$VISUAL`, or `$EDITOR` if that isn't set,
in the same way as a string. It reads them from your shell once. After you change
them, run `rex config reload`.

If the editor fails within a second of starting, its pane stays open so that you
can read the error.
