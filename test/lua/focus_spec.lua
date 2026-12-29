-- Tests which calls move the focus, against a fake rex table. The integration
-- tests have no app that could show a tab.

test("focus: the app that opened the picker shows the tab too", function()
	local performed = {}
	_G.rex = {
		call = function(method, args)
			if method == "session.view" then return { active_window_id = "window:editor" } end
			if method == "session.new_window" then return { window_id = "window:editor", block_ids = { "block:editor" } } end
			if method == "client.perform" then performed[#performed + 1] = args end
			return {}
		end,
		action = function() end, plugin = function() end,
		block = function() return { process = function() return {} end } end,
		json = { encode = function() return "{}" end },
	}
	package.loaded["rexide.picker"] = nil
	local pick = require("rexide.picker")
	pick.setup({ start = false, bind = false, editor = { "vi", "{path}" } })

	local origin = { block = "block:origin", session = "session:1", client = "client:mac" }
	local r = pick.deliver({}, { action = "open_tab", items = { { kind = "file", path = "a", abspath = "/a" } }, origin = origin, target = { new = true } })
	eq("window:editor", r.tab, "tab")
	eq(1, #performed, "calls to the app")
	eq("client:mac", performed[1].client_id)
	eq("session.select", performed[1].action)
	eq({ session_id = "session:1", window_id = "window:editor" }, performed[1].args)

	_G.rex = nil
	package.loaded["rexide.picker"] = nil
end)
