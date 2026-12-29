-- Tests setup's key bindings against a fake rex table that records what the
-- module registers.

-- fakeRex returns a fake rex table, and a new copy of the picker module that
-- uses it.
local function fakeRex()
	local got = { binds = {}, actions = {} }
	_G.rex = {
		bind = function(key, target) got.binds[key] = target end,
		action = function(a) got.actions[a.name] = a end,
		plugin = function() end,
		call = function() return {} end,
		json = { encode = function() return "{}" end },
		exec = { start = function() return {} end },
		block = function() return {} end,
	}
	package.loaded["rexide.picker"] = nil
	return got, require("rexide.picker")
end

test("setup: keys are bound to functions, so a client on another machine forwards them to this server", function()
	local cases = {
		{ name = "the default keys", bind = nil,
			keys = { "ctrl+alt+b", "ctrl+alt+c", "ctrl+alt+f", "ctrl+alt+g", "ctrl+alt+r" } },
		{ name = "keys of the user's", bind = { files = "cmd+o", resume = "shift+cmd+o", grep = false },
			keys = { "cmd+o", "shift+cmd+o" } },
		{ name = "bind = false: none", bind = false, keys = {} },
	}
	for _, tc in ipairs(cases) do
		local got, pick = fakeRex()
		pick.setup({ bin = "/nonexistent/rexide", start = false, bind = tc.bind })
		local keys = {}
		for key, target in pairs(got.binds) do
			keys[#keys + 1] = key
			-- With an action's name, the client would run the action on its
			-- own server.
			eq("function", type(target), tc.name .. ": " .. key)
		end
		table.sort(keys)
		eq(tc.keys, keys, tc.name)
		-- The actions must still exist by name, for the command palette and
		-- "rex do".
		eq("table", type(got.actions.rexide_files), tc.name .. ": rexide_files")
	end
	_G.rex = nil
	package.loaded["rexide.picker"] = nil
end)

test("setup: the editor is setup's, then the shell's $VISUAL or $EDITOR, then none", function()
	local cases = {
		{ name = "a command", opts = { editor = { "/opt/bin/neorex", "{path}" } }, want = "neorex", asks = 0 },
		{ name = "a string", opts = { editor = "nvim -p" }, want = "nvim", runs = 'exec nvim -p "$@"', asks = 0 },
		{ name = "from the shell, asked once", opts = {}, shell = "/usr/bin/emacs -nw\n", want = "emacs", asks = 1 },
		{ name = "none: it isn't guessed", opts = {}, shell = "", want = nil, asks = 2 },
	}
	for _, tc in ipairs(cases) do
		local _, pick = fakeRex()
		local asks = 0
		rex.exec.session = function() asks = asks + 1 return { ok = true, output = tc.shell } end
		tc.opts.start, tc.opts.bind = false, false
		pick.setup(tc.opts)
		pick._editor()
		local command, name = pick._editor()
		eq(tc.want, name, tc.name)
		if tc.runs then eq(tc.runs, command[3], tc.name) end
		eq(tc.asks, asks, tc.name .. ": times the shell was asked")
	end
	_G.rex = nil
	package.loaded["rexide.picker"] = nil
end)

test("setup: a source's layout goes on top of the one from setup", function()
	local _, pick = fakeRex()
	pick.setup({ start = false, bind = false, layout = { input = "bottom", preview = "left", width = 0.9 }, sources = {
		notes = { extends = "files", layout = { width = 0.5 } },
		buffers = { layout = { preview = "top" } },
	} })
	local cases = {
		files = { input = "bottom", side = "left", shown = true, width = 0.9 },
		notes = { input = "bottom", side = "left", shown = true, width = 0.5 },
		buffers = { input = "bottom", side = "top", shown = true, width = 0.5, height = 0.4 },
		select = { input = "bottom", side = "left", shown = false, width = 0.5, height = 0.4 },
	}
	for name, want in pairs(cases) do eq(want, pick.resolve(name).layout, name) end
	_G.rex = nil
	package.loaded["rexide.picker"] = nil
end)
