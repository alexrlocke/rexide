local layout = require("rexide.picker.layout")

test("layout: presets resolve, extending one another", function()
	local cases = {
		{ name = "default", want = { box = "horizontal", width = 0.8, min_width = 120 } },
		{ name = "ivy_split", want = { box = "vertical", height = 0.4, position = "bottom" } },
		{ name = "right", want = { box = "vertical", width = 40, position = "right" } },
		{ name = { preset = "vscode", layout = { width = 0.6 } }, want = { box = "vertical", width = 0.6, row = 1 } },
	}
	for _, c in ipairs(cases) do
		local l = layout.resolve(c.name, {})
		for k, v in pairs(c.want) do eq(v, l.layout[k], show(c.name) .. "." .. k) end
	end
end)

test("layout: the default preset follows the window's width", function()
	eq("horizontal", layout.resolve(nil, { cols = 160 }).layout.box)
	eq(30, layout.resolve(nil, { cols = 100 }).layout.min_height)
	eq("telescope", (function() local seen
		layout.resolve(function(c) seen = c.cols >= 50 and "telescope" or "ivy" return seen end, { cols = 60 })
		return seen end)())
end)

test("layout: placement of floats and splits", function()
	local cases = {
		{ name = "default", cols = 200, rows = 50, want = { kind = "float", x = 20, y = 5, w = 160, h = 40 } },
		-- min_width wins over the width of 0.8, but never exceeds the window.
		{ name = "default", cols = 130, rows = 40, want = { kind = "float", x = 5, y = 4, w = 120, h = 32 } },
		{ name = "vscode", cols = 200, rows = 50, want = { kind = "float", x = 60, y = 1, w = 80, h = 20 } },
		{ name = "select", cols = 300, rows = 50, want = { kind = "float", x = 100, y = 15, w = 100, h = 20 } },
		{ name = "ivy", cols = 200, rows = 50, want = { kind = "float", x = 0, y = 30, w = 200, h = 20 } },
		{ name = "sidebar", cols = 200, rows = 50, want = { kind = "split", position = "left", size = 40, total = 200 } },
		{ name = "ivy_split", cols = 200, rows = 50, want = { kind = "split", position = "bottom", size = 20, total = 50 } },
	}
	for _, c in ipairs(cases) do
		eq(c.want, layout.placement(layout.resolve(c.name, {}), c.cols, c.rows), c.name .. " " .. c.cols)
	end
end)

-- wins returns the position of each window as a short string: name@x,y wxh.
local function wins(boxes)
	local out = {}
	for _, b in ipairs(boxes) do
		if b.win then out[#out + 1] = ("%s@%d,%d %dx%d"):format(b.win, b.x, b.y, b.w, b.h) end
	end
	return table.concat(out, " ")
end

test("layout: windows inside the frame", function()
	local cases = {
		-- The left box has a border on all sides. The input is one row with a
		-- bottom border.
		{ name = "default", w = 100, h = 30, want = "input@2,2 48x1 list@2,4 48x26 preview@52,2 48x28" },
		{ name = "vertical", w = 80, h = 30, want = "input@2,2 78x1 list@2,4 78x15 preview@2,20 78x10" },
		{ name = "vscode", w = 80, h = 16, want = "input@2,2 78x1 list@2,4 78x13" },
		{ name = "telescope", w = 100, h = 30, want = "list@2,2 53x25 input@2,29 53x1 preview@57,2 43x28" },
		{ name = "ivy", w = 100, h = 20, want = "input@1,2 100x1 list@1,4 40x17 preview@42,4 59x17" },
		{ name = "dropdown", w = 80, h = 40, want = "preview@2,2 78x14 input@2,18 78x1 list@2,20 78x20" },
		{ name = "sidebar", w = 40, h = 50, want = "input@2,2 38x1 list@1,4 40x27 preview@1,32 40x19" },
	}
	for _, c in ipairs(cases) do
		eq(c.want, wins(layout.compute(layout.resolve(c.name, {}), c.w, c.h)), c.name)
	end
end)

test("layout: hiding the preview gives its room to the list", function()
	local l = layout.resolve("default", {})
	eq("input@2,2 98x1 list@2,4 98x26", wins(layout.compute(l, 100, 30, { hidden = { preview = true } })))
	-- The hidden preview of vscode can be shown.
	l = layout.resolve("vscode", {})
	eq(true, wins(layout.compute(l, 80, 30, { hidden = { preview = false } })):find("preview") ~= nil)
end)

test("layout: title tokens", function()
	local cases = {
		{ "{title} {live} {flags}", { title = "Grep", live = true, flags = "hidden" }, " Grep live hidden " },
		{ "{title} {live} {flags}", { title = "Files" }, " Files " },
		{ "{preview:Preview}", {}, " Preview " },
		{ "{preview}", { preview = "a.go" }, " a.go " },
		{ "{preview}", {}, nil },
		{ "{layout}", { layout = "ivy" }, " ivy " },
		{ "{layout}", {}, nil },
	}
	for _, c in ipairs(cases) do eq(c[3], layout.title(c[1], c[2]), c[1]) end
end)

-- The block receives the layout as JSON, which cannot represent a table that
-- is both a list and a map. wire moves the children to a children field. A
-- list that JSON turned into an object, such as { "1": ..., "2": ... }, must
-- also work.
test("layout: a layout survives JSON", function()
	local cases = {
		{ name = "wire form", via = function(l) return vim.json.decode(vim.json.encode(layout.wire(l))) end },
		{ name = "list as an object", via = function(l)
			local function obj(n)
				if type(n) ~= "table" then return n end
				local o = {}
				for k, v in pairs(n) do o[type(k) == "number" and tostring(k) or k] = obj(v) end
				return o
			end
			return obj(l)
		end },
	}
	for _, c in ipairs(cases) do
		for _, preset in ipairs({ "default", "telescope", "ivy", "sidebar" }) do
			local l = layout.resolve(preset, {})
			eq(wins(layout.compute(l, 100, 30)), wins(layout.compute(c.via(l), 100, 30)), c.name .. ": " .. preset)
		end
	end
end)

test("layout: border styles take their cells, and draw with their own characters", function()
	local cases = {
		-- The edges are top, bottom, left and right, followed by whether a
		-- line is drawn.
		{ border = true, edges = { 1, 1, 1, 1, true }, tl = "╭" },
		{ border = "rounded", edges = { 1, 1, 1, 1, true }, tl = "╭" },
		{ border = "single", edges = { 1, 1, 1, 1, true }, tl = "┌" },
		{ border = "double", edges = { 1, 1, 1, 1, true }, tl = "╔" },
		{ border = "bold", edges = { 1, 1, 1, 1, true }, tl = "┏" },
		{ border = "solid", edges = { 1, 1, 1, 1, true }, tl = " " },
		{ border = "top_bottom", edges = { 1, 1, 0, 0, true }, tl = "╭" },
		-- A shadow falls to the right and below, so the top and left have no
		-- edge.
		{ border = "shadow", edges = { 0, 1, 0, 1, true }, tl = " " },
		{ border = "hpad", edges = { 0, 0, 1, 1, false }, tl = "╭" },
		{ border = "none", edges = { 0, 0, 0, 0, false }, tl = "╭" },
	}
	for _, c in ipairs(cases) do
		eq(c.edges, { layout.edges(c.border) }, show(c.border))
		eq(c.tl, layout.chars(c.border).tl, show(c.border) .. " tl")
	end
end)

test("layout: fullscreen fills the window, whatever the sizes", function()
	local cases = {
		{ name = "on the layout", spec = { preset = "select", layout = { fullscreen = true } } },
		{ name = "on the preset", spec = { preset = "vscode", fullscreen = true } },
	}
	for _, c in ipairs(cases) do
		eq({ kind = "float", x = 0, y = 0, w = 200, h = 50 }, layout.placement(layout.resolve(c.spec, {}), 200, 50), c.name)
	end
end)

test("layout: a footer is carried to its box", function()
	local l = layout.resolve({ preset = "vertical", layout = { footer = "{layout}", footer_pos = "right" } }, {})
	local root = layout.compute(l, 80, 30)[1]
	eq("{layout}", root.footer)
	eq("right", root.footer_pos)
end)

test("layout: the preset a layout config names", function()
	local cases = {
		{ name = "a preset", spec = "ivy", want = "ivy" },
		{ name = "the default, wide", spec = nil, cols = 160, want = "default" },
		{ name = "the default, narrow", spec = nil, cols = 100, want = "vertical" },
		{ name = "a function", spec = function(c) return c.cols > 50 and "telescope" or "ivy" end, cols = 60, want = "telescope" },
		{ name = "a preset table", spec = { preset = "dropdown" }, want = "dropdown" },
		-- A preset with changes is a custom layout, so it has no name.
		{ name = "a preset, changed", spec = { preset = "vscode", layout = { width = 0.6 } }, want = nil },
	}
	for _, c in ipairs(cases) do eq(c.want, layout.name(c.spec, { cols = c.cols }), c.name) end
end)

test("layout: every preset cycle_layout steps through exists", function()
	for _, name in ipairs(layout.cycle) do
		eq("table", type(layout.resolve(name, {}).layout), name)
	end
end)

test("layout: rex lines up the preview with the input and the list", function()
	local by = {}
	for _, b in ipairs(layout.compute(layout.resolve("rex", {}), 100, 30)) do
		if b.win then by[b.win] = { b.x, b.y, b.w, b.h } end
	end
	eq({ input = { 4, 3, 44, 2 }, list = { 3, 5, 46, 22 }, preview = { 53, 5, 46, 24 }, status = { 4, 27, 44, 2 } }, by)
end)
