# The preview block

rexide's preview is a Rex block that you can use without the picker. Use it to
show a file, a directory or some text in a pane, from a script or from your own
Rex config.

Files have syntax colours if [bat](https://github.com/sharkdp/bat) is installed.
The block is called `dev.rexide.preview`, and it is available as soon as rexide
is [set up](../README.md#install).

## Open a preview

Use `rex block new` with the path of a file. This opens the preview in a pane next
to the current one:

```sh
rex block new dev.rexide.preview '{"path": "~/project/main.go", "line": 42}'
```

The command prints the ID of the new block. Keep it if you want to change the
preview later.

## Change what it shows

Call the block's `show` method. It replaces the content and keeps the pane:

```sh
block=$(rex block new --focus=false dev.rexide.preview '{"path": "~/project/main.go"}')

# Show another file, relative to a directory.
rex block call -b "$block" show '{"path": "lib/util.go", "directory": "~/project"}'

# Show some text.
rex block call -b "$block" show '{"text": "All tests passed", "title": "Tests"}'
```

From Lua, call the method on the block:

```lua
rex.block(id):show({ path = "/home/me/project/main.go", line = 42 })
```

## Options

You can use the same options to open a preview and to call `show`. Set either
`path` or `text`.

| Option | Description |
| --- | --- |
| `path` | The file or directory to show. It can start with `~`. |
| `directory` | The directory that a relative `path` starts from. It is required if `path` is relative. |
| `line` | The line to highlight and scroll to. The first line is 1. |
| `text` | Text to show instead of a file |
| `title` | The name of the pane. The default is the path. |

If something is wrong, such as a file that doesn't exist, the preview shows the
error in its pane.

The preview names its pane after what it shows. If you give the pane a name
yourself, the preview keeps it.

## Keys

| Key | What it does |
| --- | --- |
| Up, Down, `k`, `j` | Scroll by a line |
| Page Up, Page Down, Space | Scroll by a page |
| Ctrl+U, Ctrl+D | Scroll by half a page |
| Home, End, `g`, `G` | Go to the start or the end |

You can also scroll with the mouse wheel.
