local layout = require("rexide.picker.layout")

test("layout: the bounds are centred, and leave room for the text", function()
	local cases = {
		{ name = "beside", l = { side = "right" }, cols = 200, rows = 50, want = { 30, 7, 140, 35 } },
		{ name = "stacked", l = { side = "top" }, cols = 200, rows = 50, want = { 50, 5, 100, 40 } },
		{ name = "at least 100 columns", l = { side = "left" }, cols = 120, rows = 50, want = { 10, 7, 100, 35 } },
		{ name = "never more than the window", l = { side = "bottom" }, cols = 60, rows = 20, want = { 0, 0, 60, 20 } },
		{ name = "fractions", l = { side = "right", width = 0.5, height = 0.4 }, cols = 200, rows = 50, want = { 50, 15, 100, 20 } },
		{ name = "cells", l = { side = "right", width = 60, height = 12 }, cols = 200, rows = 50, want = { 70, 19, 60, 12 } },
		{ name = "the whole window", l = { side = "right", width = 1, height = 1 }, cols = 200, rows = 50, want = { 0, 0, 200, 50 } },
	}
	for _, c in ipairs(cases) do
		local b = layout.bounds(c.l, c.cols, c.rows)
		local cells = {}
		for i, v in ipairs(b) do cells[i] = math.floor(v * (i % 2 == 1 and c.cols or c.rows) + 0.5) end
		eq(c.want, cells, c.name)
	end
end)

test("layout: the split for a preview on each side", function()
	local cases = {
		{ l = { side = "right", preview_size = 0.25 }, want = { direction = "horizontal", side = "after", ratio = 0.75 } },
		{ l = { side = "left", preview_size = 0.25 }, want = { direction = "horizontal", side = "before", ratio = 0.25 } },
		{ l = { side = "bottom", preview_size = 0.25 }, want = { direction = "vertical", side = "after", ratio = 0.75 } },
		{ l = { side = "top" }, want = { direction = "vertical", side = "before", ratio = 0.4 } },
	}
	for _, c in ipairs(cases) do eq(c.want, layout.split(c.l), c.l.side) end
end)
