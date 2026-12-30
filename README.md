# rexide

A fast & configurable picker built for Rex (For now...) . Built to be a 
high-quality primitive that any terminal app running in rex can benefit from.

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

Download the latest release for your OS and architecture (macOS or Linux,
x86_64 or arm64):

```sh
curl -fsSL https://raw.githubusercontent.com/alexrlocke/rexide/main/install.sh | sh
```

This puts the binary in `~/.local/bin` and its Lua files and editor plugins in
`~/.local/share/rexide`. You can also install it with [Homebrew](#homebrew),
[Nix](#nix) or [from source](#build-from-source). Then set it up:

```sh
rexide setup        # writes the rexide block in ~/.config/rex/init.lua
rex config reload
rexide doctor       # in a Rex block: checks the lot, says what to fix
```

The first time you run `rexide setup`, it asks which coding agent and editor
[Ctrl+Y](docs/editors.md) should open. To skip the questions, choose them with flags:

```sh
rexide setup --agent claude --editor nvim
```

To open picks in Neovim, neorex or Vim, also
[set up the editor plugin](docs/editors.md#set-up-the-plugins).

Install ripgrep and bat too, unless you use Homebrew or Nix, which include them.
Without them, files come from `find`, grep from `grep -r`, and previews are plain text.

Rex may run rexide without your shell's PATH. rexide also looks next to its own binary
and in the usual install directories, such as Homebrew's. If yours are somewhere else,
set `rg = "/path/to/rg"` and `bat = "/path/to/bat"` in `pick.setup`.

Release tarballs are signed with [minisign](https://jedisct1.github.io/minisign/).
The install script checks the signature when minisign is installed. To check a
tarball you downloaded yourself:

```sh
minisign -Vm rexide-aarch64-macos.tar.gz -P RWQQJtWxf34KVgDlKtZD/NvjreDG28UlVyhgKwQwZ5r3DQCwq5TkI3F5
```

### Homebrew

On macOS or Linux:

```sh
brew install alexrlocke/tap/rexide
```

### Nix

The flake builds rexide for Linux and Apple Silicon Macs, and puts `rg` and `bat`
on its PATH:

```sh
nix profile install github:alexrlocke/rexide
```

Or add it as a flake input:

```nix
inputs.rexide.url = "github:alexrlocke/rexide";
```

then either use
`inputs.rexide.packages.${pkgs.stdenv.hostPlatform.system}.default`, or add
`inputs.rexide.overlays.default` to your nixpkgs overlays and use
`pkgs.rexide`.

### Build from source

You need Go 1.27 and make:

```sh
git clone https://github.com/alexrlocke/rexide
cd rexide
make install                      # to ~/.local
make install PREFIX=/some/where   # or somewhere else
```

This puts the binary in `bin` and the Lua files, editor plugins and agent skill
in `share/rexide`. Keep the two together: `rexide setup` finds the Lua files
from the binary's path. Make sure that `~/.local/bin` is on your PATH. `make
uninstall` removes both.

To work on rexide, run `make` and then `./rexide setup`, which points the config
at the checkout. `make test` runs the Go tests, `make test-editors` runs the Lua
and editor plugin tests, and `nix develop` has Go and the other tools.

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
