-- The layout of the picker. It says where the input and the preview go, and how
-- large the picker is. This module only does calculations, and makes no calls
-- to Rex.
--
-- The layout option of setup, or of a source, is a table with these fields. All
-- of them are optional:
--
--   input          where the input is: "top" (the default) or "bottom"
--   preview        the side of the picker that the preview is on: "right",
--                  "bottom", "left" or "top". Use false to open without the
--                  preview, or true to open with it.
--   width, height  the size of the picker and the preview together. A number up
--                  to 1 is a fraction of the window, and a larger one is a number
--                  of cells.
--   preview_size   the fraction of that size that the preview takes
--
-- The functions below take a layout in the form that combine returns.

local M = {}

-- The order in which the cycle_preview action moves the preview. Each key is a
-- side, and its value is the side that comes next.
M.next_side = { right = "bottom", bottom = "left", left = "top", top = "right" }

-- The default sizes when the preview is beside the picker, and when it is above
-- or below. The minimum and maximum sizes are in cells. Beside the picker, the
-- preview gets 80 to 100 columns and the list gets 40 to 50. The status line fits in
-- 50 columns, even with a long hint such as "send → running agent (3)…".
local beside = { width = 0.8, height = 0.8, preview_size = 2 / 3, min_width = 120, max_width = 150, min_height = 10 }
local stacked = { width = 0.5, height = 0.8, preview_size = 0.6, min_width = 80, min_height = 30 }

-- The minimum sizes in cells when the config sets a fraction.
local MIN_WIDTH, MIN_HEIGHT = 80, 10

-- defaults returns the default sizes for a preview on the given side.
local function defaults(side)
	return (side == "left" or side == "right") and beside or stacked
end

-- combine(a, b) returns the options in a with the ones in b on top. Each
-- argument is a layout option, or the result of another call to combine.
--
-- In the result, two fields replace preview. side is the side that the preview
-- is on, and shown is whether the picker opens with it. A source that sets
-- preview = false therefore keeps the side from setup, and the preview opens
-- there when the user asks for it.
function M.combine(a, b)
	local out = a and M.combine(nil, a) or {}
	for k, v in pairs(b or {}) do
		if k ~= "preview" then out[k] = v
		elseif type(v) == "boolean" then out.shown = v
		else out.side, out.shown = v, true end
	end
	return out
end

-- cells converts a width or height from the config to a number of cells. total
-- is the size of the window, and default is the fraction to use if value is
-- nil. The result is at least min for a fraction from the config, and at least
-- default_min for the default.
local function cells(value, total, min, default, default_min)
	if value and value > 1 then return math.min(value, total) end
	local n = math.floor(total * (value or default) + 0.5)
	return math.min(math.max(n, value and min or default_min), total)
end

-- bounds(l, cols, rows) returns the bounds of the layer that holds the picker
-- and the preview. The layer is in the middle of a window of cols by rows
-- cells. The result is { x, y, width, height }, in fractions of the window.
function M.bounds(l, cols, rows)
	local d = defaults(l.side)
	local w = cells(l.width, cols, MIN_WIDTH, d.width, d.min_width)
	if not l.width then w = math.min(w, d.max_width or w) end
	local h = cells(l.height, rows, MIN_HEIGHT, d.height, d.min_height)
	return { math.floor((cols - w) / 2) / cols, math.floor((rows - h) / 2) / rows, w / cols, h / rows }
end

-- split(l) returns how to split the layer between the picker and the preview.
-- The result is { direction, side, ratio }, with the meaning that these
-- arguments have in session.new_split. The new pane in that split is the
-- preview.
function M.split(l)
	local size = l.preview_size or defaults(l.side).preview_size
	local before = l.side == "left" or l.side == "top"
	return {
		direction = (l.side == "left" or l.side == "right") and "horizontal" or "vertical",
		side = before and "before" or "after",
		-- The ratio is the size of the first pane, which may be the picker.
		ratio = before and size or 1 - size,
	}
end

-- preview_block(pair) returns the description of a picker's preview block, in
-- the form that Rex takes as a layout. See preview.lua for pair.
function M.preview_block(pair)
	return { block = { flavor = "dev.rexide.preview", label = "Preview", options = { pair = pair } } }
end

return M
