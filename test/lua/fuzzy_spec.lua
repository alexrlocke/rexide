local fuzzy = require("rexide.picker.fuzzy")
local keys = require("rexide.picker.keys")

local function ranked(texts, q)
	local out = {}
	for _, r in ipairs(fuzzy.filter(texts, q)) do out[#out + 1] = texts[r[1]] end
	return table.concat(out, ",")
end

test("fuzzy: filters and ranks short lists", function()
	local menu = { "Open File", "Open Recent", "Close Window", "Toggle Preview", "openssl" }
	local cases = {
		{ "", "Open File,Open Recent,Close Window,Toggle Preview,openssl" },
		{ "or", "Open Recent,Toggle Preview" },
		{ "Op", "Open File,Open Recent" },
		{ "op fi", "Open File" },
		{ "zz", "" },
		{ "tp", "Toggle Preview" },
	}
	for _, c in ipairs(cases) do eq(c[2], ranked(menu, c[1]), c[1]) end
	eq({ 1, 6 }, fuzzy.filter({ "Open File" }, "of")[1][3])
end)

test("keys: defaults and the user's keys", function()
	local k = keys.build({ keys = { ["alt+."] = "toggle_hidden", ["ctrl+."] = false, ["ctrl+y"] = "copy", ["ctrl+t"] = false } })
	eq("toggle_hidden", k["alt+."])
	eq(nil, k["ctrl+."])
	eq("copy", k["ctrl+y"])
	eq(nil, k["ctrl+t"])
	eq("confirm", k["enter"])
	eq("toggle_regex", k["ctrl+r"])
end)

test("keys: no default needs a key a Mac doesn't send", function()
	for k in pairs(keys.build({})) do
		assert(not k:find("alt+", 1, true), k .. " types a symbol on a Mac")
		assert(k ~= "ctrl+up" and k ~= "ctrl+down", k .. " is Mission Control's")
	end
end)
