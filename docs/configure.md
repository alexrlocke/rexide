# Configuring rexide

The details behind the README's [Configure](../README.md#configure) section.

## Keys from another machine

`bind` binds each key to a Lua function, not
to the action's name. The Rex app on a Mac or Windows runs actions from its
own bundled server's config, even over a pane on a remote host; but it
sends a key bound to a function to the server that owns the pane. So the
keys work from a laptop's app over panes on the machine rexide runs on, with
nothing to set up on the laptop. Binding a key yourself with
`rex.bind(key, "rexide_files")` works only from an app on the same machine;
from elsewhere, bind a function:
`rex.bind(key, function(ctx) pick.open("files", ctx, {}) return true end)`.
A shortcut set in the app itself still wins over the config.

## Layouts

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

The `cycle_layout` action, which has no key by default, moves to the next preset of `layouts` (by default `default`,
`vertical`, `ivy`, `telescope`, `dropdown`, `vscode`, `sidebar`). A
floating picker changes where it is. A change to or from a split opens the
picker again, with its query, except for a `rexide pick` waiting on it.
`backdrop` and `auto_hide` are accepted and do nothing: a Rex layer can't
dim what's under it, and the picker's input never loses the keyboard.

## Adapters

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
