local adapters = require("rexide.picker.adapters")

-- Processes as reported by Rex's process method for a terminal block.
local origins = {
	-- On Linux the process is named after its version. On macOS, below, it is
	-- named after the app.
	claude = { name = "2.1.358", argv0 = "claude", path = "/home/a/.local/share/claude/versions/2.1.358", invoked_path = "/home/a/.local/bin/claude", cwd = "/home/a/proj" },
	claude_mac = { name = "claude", argv0 = "claude", path = "/Users/a/.local/share/claude/versions/bundles/2.1.353/claude.app/Contents/MacOS/claude", cwd = "/Users/a/proj" },
	neorex = { name = "neorex", argv0 = "neorex", cwd = "/home/a/proj" },
	fish = { name = "fish", argv0 = "-fish", path = "/nix/store/x-fish/bin/fish", cwd = "/home/a/proj" },
	bash = { name = "bash", argv0 = "bash", cwd = "/home/a/proj" },
	nvim = { name = "nvim", argv0 = "nvim", cwd = "/home/a/proj" },
	emacs = { name = "emacs-30.1", argv0 = "emacs", cwd = "/home/a/proj" },
	emacs_nix = { name = ".emacs-wrapped", cwd = "/home/a/proj" },
	ssh = { name = "ssh", argv0 = "ssh", cwd = "/home/a" },
	codex = { name = "codex", argv0 = "codex", cwd = "/home/a/proj" },
	python = { name = "python3", argv0 = "python3", cwd = "/home/a/proj" },
	browser = { flavor = "com.superlogical.fs.browser", cwd = "/home/a/proj" },
}

test("adapters: built-ins match the app", function()
	local cases = { claude = "claude", claude_mac = "claude", neorex = "nvim", fish = "fish", bash = "bash", nvim = "nvim", emacs = "emacs", emacs_nix = "emacs", ssh = "ssh", codex = "agent", python = "default", browser = "default" }
	for o, want in pairs(cases) do eq(want, adapters.find(origins[o]).name, o) end
end)

test("adapters: user adapters come first, and can change a built-in", function()
	local user = {
		{ name = "py", match = { name = "python3" }, enter = { any = { insert = "'{abspath}'" } } },
		{ name = "claude", enter = { file = { submit = "@{relpath} " } } },
		{ name = "mine", match = function(o) return o.cwd == "/home/a" end, enter = { any = { insert = "{abspath}" } } },
	}
	eq("py", adapters.find(origins.python, user).name)
	local c = adapters.find(origins.claude, user)
	eq("claude", c.name)
	eq({ submit = "@{relpath} " }, c.enter.file)
	-- The other entries of the built-in adapter stay the same.
	eq({ insert = "@{loc|cc} " }, c.enter.match)
	-- An adapter can match with a function. User adapters are checked first.
	eq("mine", adapters.find(origins.ssh, user).name)
	-- An adapter can be turned off.
	eq("default", adapters.find(origins.fish, { { name = "fish", enabled = false } }).name)
end)

test("adapters: templates", function()
	local item = { kind = "match", path = "docs/My Notes.md", abspath = "/home/a/proj/docs/My Notes.md", line = 5, text = "x" }
	local range = { kind = "range", abspath = "/home/a/proj/src/a.go", line = 5, end_line = 9 }
	local plain = { kind = "file", abspath = "/home/a/proj/src/a.go" }
	local o = { cwd = "/home/a/proj" }
	local cases = {
		{ "@{relpath|cc} ", plain, "@src/a.go " },
		{ "@{loc|cc} ", item, '@"docs/My Notes.md#L5" ' },
		{ "@{loc|cc} ", range, "@src/a.go#L5-9 " },
		{ "{relpath|fish}", item, "'docs/My Notes.md'" },
		{ "{relpath|sh}", { abspath = "/home/a/proj/it's.md" }, "'it'\\''s.md'" },
		{ "{relpath|sh}", plain, "src/a.go" },
		{ "{abspath|uri}", item, "file:///home/a/proj/docs/My%20Notes.md" },
		{ "{relpath|name}", item, "My Notes.md" },
		{ "{path|abs}", plain, "/home/a/proj/src/a.go" },
		{ "{relpath}:{line}", item, "docs/My Notes.md:5" },
		{ "{nope}", plain, "{nope}" },
		{ function(it, org) return it.abspath .. "@" .. org.cwd end, plain, "/home/a/proj/src/a.go@/home/a/proj" },
	}
	for _, c in ipairs(cases) do eq(c[3], adapters.render(c[1], c[2], o), tostring(c[1])) end
	-- relpath can go up a few levels from the working directory.
	eq("../lib/x.go", adapters.render("{relpath}", { abspath = "/home/a/lib/x.go" }, { cwd = "/home/a/proj" }))
	eq("/etc/hosts", adapters.render("{relpath}", { abspath = "/etc/hosts" }, { cwd = "/home/a/proj" }))
end)

test("adapters: several items", function()
	local items = { { abspath = "/p/a.go" }, { abspath = "/p/b.go" } }
	local o = { cwd = "/p" }
	eq("@a.go @b.go ", adapters.text({}, "@{relpath} ", items, o))
	eq("a.go b.go", adapters.text({}, "{relpath}", items, o))
	eq("[a.go, b.go]", adapters.text({ join = ", ", prefix = "[", suffix = "]" }, "{relpath}", items, o))
end)

test("adapters: entries, sinks and the footer hint", function()
	local claude = adapters.find(origins.claude)
	eq("insert", (adapters.sink(adapters.entry(claude, "file"))))
	eq("@path → Claude Code", adapters.describe(claude, "file"))
	eq("@path#L1 → Claude Code", adapters.describe(claude, "match"))
	eq("open → Neovim", adapters.describe(adapters.find(origins.nvim), "file"))
	eq("nothing: no plugin for Emacs", adapters.describe(adapters.find(origins.emacs), "file"))
	-- There is no copy sink.
	eq(nil, (adapters.sink({ copy = "{path}" })))
	eq("path → fish", adapters.describe(adapters.find(origins.fish), "file"))
	-- An adapter with no entry for a kind uses the default adapter's entry.
	eq({ insert = "{text}" }, adapters.entry({ enter = { file = { insert = "x" } } }, "item"))
end)

test("adapters: chunks keep characters whole", function()
	eq({ "abc", "def", "g" }, adapters.chunks("abcdefg", 3))
	eq({ "ab", "éc" }, adapters.chunks("abéc", 3))
	eq({ "short" }, adapters.chunks("short", 800))
end)

test("adapters: the command for a new editor", function()
	local vi = { "neorex", "+{line}", "{path}" }
	local file = { kind = "file", path = "a.go", abspath = "/p/a.go" }
	local hit = { kind = "match", path = "b c.go", abspath = "/p/b c.go", line = 5, col = 2 }
	local cases = {
		{ "no line: no +", vi, { file }, { "neorex", "/p/a.go" } },
		{ "at a line", vi, { hit }, { "neorex", "+5", "/p/b c.go" } },
		{ "only the first at its line", vi, { hit, file }, { "neorex", "+5", "/p/b c.go", "/p/a.go" } },
		{ "a line on another file is ignored", vi, { file, hit }, { "neorex", "/p/a.go", "/p/b c.go" } },
		{ "two matches in a file open it once", vi, { hit, { path = "b c.go", abspath = "/p/b c.go", line = 9 } }, { "neorex", "+5", "/p/b c.go" } },
		{ "arguments after the path", { "ed", "{path}", "--wait" }, { file, hit }, { "ed", "/p/a.go", "/p/b c.go", "--wait" } },
	}
	for _, c in ipairs(cases) do eq(c[4], adapters.editor_command(c[2], c[3]), c[1]) end
end)
