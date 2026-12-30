# Using rexide with editors and coding agents

rexide can send the files you pick to an editor or a coding agent:

- [Pick over an editor](#set-up-the-plugins), and the file opens in it. This
  needs a plugin.
- [Open the file in an editor](#open-in-an-editor) while picking over another app,
  such as Claude Code or a shell.
- [Send the file to a coding agent](#send-to-a-coding-agent) while picking over
  another app, such as a shell or an editor.

## Set up the plugins

The plugins come with rexide, in `share/rexide`: `~/.local/share/rexide` if you used
the install script or `make install`, `$(brew --prefix)/share/rexide` with
Homebrew, or `~/.nix-profile/share/rexide` after `nix profile install`.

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

After the editors, Ctrl+Y offers any [coding agents](#send-to-a-coding-agent).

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

The `editor` option sets the command for a new editor. The [setup
command](configure.md#the-setup-command) can write it for you, as in
`rexide setup --editor nvim`. To write it yourself, use a list with the program and
its arguments:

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

## Send to a coding agent

You can send files to a coding agent, such as Claude Code or codex, without leaving
the app you are in. Press Ctrl+Y until the footer shows the agent, and then press
Enter:

| Footer | What Enter does |
| --- | --- |
| `@path → Claude Code (rexide)` | adds the path to the prompt of the agent running in the `rexide` folder |
| `send → running agent (3)…` | lists the three running agents, so you can choose one |
| `@path → new Claude Code` | starts a new agent with the path in its prompt |

rexide only fills in the prompt, so you can finish writing it before you send it. To
send it to a running agent straight away, use [`submit`](configure.md#choose-what-enter-does)
in its adapter.

The [adapter](configure.md#adapters) for the agent sets the form of the path. For
example, Claude Code gets `@main.go`, or `@main.go#L12` for a grep match. The path is
relative to the agent's working directory.

### In a running agent

rexide offers the agents that are running in the same Rex session, except the one
under the picker. They don't need a plugin.

When you press Enter, the focus moves to the agent. Ctrl+S, Ctrl+V and Ctrl+T do the
same as Enter. As with editors, the Rex app shows an agent in another tab only if its
Remote Control setting is on.

If several agents are running, the list shows the folder of each one and the title of
its terminal. Claude Code sets the title to its current task, which helps you to tell
two agents apart.

An agent may be waiting for an answer from you, such as a permission. If it reports
this to Rex, as Claude Code does, the picker shows a message and stays open. If it
doesn't, it may take the path as your answer.

rexide knows Claude Code, codex, gemini, aider, opencode, amp, cursor-agent, crush,
goose and qwen. To add another one, write an
[adapter](configure.md#adapters-for-coding-agents) for it.

### In a new agent

rexide offers a new agent only if you set the [`agent` option](#the-agent-option).

The key you press decides where the agent opens:

| Key | Opens the agent |
| --- | --- |
| Enter, Ctrl+V | to the right |
| Ctrl+S | below |
| Ctrl+T | in a new tab |

The agent starts in the working directory of the pane you came from. If you select
several files, they all go in the same prompt. When you quit the agent, its pane
closes and you return to where you were.

## The agent option

The `agent` option sets the command for a new agent. For Claude Code, the [setup
command](configure.md#the-setup-command) can write it for you, as in
`rexide setup --agent claude`. To write it yourself, use a list with the program and
its arguments:

```lua
require("rexide.picker").setup({
  agent = { "claude", "--prefill", "{prompt}" },
})
```

rexide replaces `{prompt}` with the files you picked. Always include it, because the
agent starts with an empty prompt without it. The other
[template fields](configure.md#templates) don't work here.

The command must fill in the prompt without sending it. For Claude Code, use
`--prefill` as above, which works in version 2.1.358. Don't pass the prompt as a plain
argument, as in `claude "{prompt}"`, because Claude Code then sends it straight away.
For other agents, check which options they have.
