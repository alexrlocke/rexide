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
