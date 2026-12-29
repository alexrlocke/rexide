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

The first time you run `rexide setup`, it asks which coding agent and editor
[Ctrl+Y](docs/editors.md) should open. To skip the questions, choose them with flags:

```sh
rexide setup --agent claude --editor nvim
```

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
| Ctrl+Y | change where Enter sends the file: the app here, an editor or a coding agent |
| Ctrl+G | live grep ⇄ filter the matches |
| Ctrl+., Ctrl+X, Ctrl+R | hidden files, ignored files, regex |
| Ctrl+O | show or hide the preview |
| Ctrl+L | move the preview to another side |
| Ctrl+F, Ctrl+B | scroll the preview |
| Shift+Up, Shift+Down | earlier queries |

The actions that follow symbolic links and maximize the picker have no key by
default. See [Keys](docs/configure.md#keys).

Search syntax is fzf's: `foo bar` (both), `'exact`, `^prefix`, `suffix$`,
`!not`, `a | b`. Lower case matches either case; an upper-case letter makes
the search case-sensitive.

### With editors and coding agents

Picking a file over an editor opens it in the current window. This needs the
[editor plugin](docs/editors.md#set-up-the-plugins).

From any other app, press Ctrl+Y to open the file in an editor or send it to a
coding agent, such as Claude Code. Each press moves to the next option, and the
footer shows what Enter will do. See [docs/editors.md](docs/editors.md).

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

`--preview` says where to show the preview: `right`, `bottom`, `left`, `top` or
`off`.

You can also show a file in rexide's preview without opening the picker. See
[docs/preview.md](docs/preview.md).

The Claude Code skill in `skills/rexide-picker` teaches agents to use it,
and to run `rexide doctor` when something's wrong.

## Configure

Set your options in Rex's `init.lua`, then run `rex config reload`:

```lua
require("rexide.picker").setup({
  layout = { input = "bottom", preview = "right" }, -- where the input and the preview go
  hidden = true,                                -- list dot files
  editor = { "neorex", "+{line}", "{path}" },   -- the new editor that Ctrl+Y offers
  agent = { "claude", "--prefill", "{prompt}" }, -- the new agent that Ctrl+Y offers
  bind = { files = "ctrl+p", grep = "ctrl+/" }, -- the keys that open pickers
})
```

You can add these to the block that `rexide setup` wrote. Once you have edited the
block, setup [doesn't change it](docs/configure.md#run-setup-again).

[docs/configure.md](docs/configure.md) covers the rest: every option, the layout,
your own lists to pick from, and what Enter does in each app.
