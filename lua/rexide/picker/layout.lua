-- Layouts for the rexide picker. The config uses this module to place the
-- picker, and the block uses it to draw the picker. It makes no calls to Rex.
--
-- A layout is a tree of boxes. Each box is "horizontal" or "vertical", and
-- holds other boxes or one of the windows "input", "list", "preview" and
-- "status". The status window is optional. It shows the hint and the count,
-- which are in the input if a layout has no status window.
--
-- A size below 1 is a fraction of the parent, and a size of 1 or more is a
-- number of cells. A size of 0 fills the parent.

local M = {}

-- The built-in presets. They are adapted from snacks.nvim, which is licensed
-- under the Apache License 2.0. See licenses/snacks.nvim.txt for its terms.
-- https://github.com/folke/snacks.nvim/blob/main/lua/snacks/picker/config/layouts.lua
--
-- Changes for rexide: the backdrop and main-window preview options are
-- removed, the split presets are defined differently, and the rex preset is new.
M.presets = {
	default = {
		layout = {
			box = "horizontal", width = 0.8, min_width = 120, height = 0.8,
			{ box = "vertical", border = true, title = "{title} {live} {flags}",
				{ win = "input", height = 1, border = "bottom" },
				{ win = "list", border = "none" },
			},
			{ win = "preview", title = "{preview}", border = true, width = 0.5 },
		},
	},
	vertical = {
		layout = {
			width = 0.5, min_width = 80, height = 0.8, min_height = 30,
			box = "vertical", border = true, title = "{title} {live} {flags}", title_pos = "center",
			{ win = "input", height = 1, border = "bottom" },
			{ win = "list", border = "none" },
			{ win = "preview", title = "{preview}", height = 0.4, border = "top" },
		},
	},
	vscode = {
		hidden = { "preview" },
		layout = {
			row = 1, width = 0.4, min_width = 80, height = 0.4, border = "none", box = "vertical",
			{ win = "input", height = 1, border = true, title = "{title} {live} {flags}", title_pos = "center" },
			{ win = "list", border = "hpad" },
			{ win = "preview", title = "{preview}", border = true },
		},
	},
	telescope = {
		reverse = true,
		layout = {
			box = "horizontal", width = 0.8, height = 0.9, border = "none",
			{ box = "vertical",
				{ win = "list", title = " Results ", title_pos = "center", border = true },
				{ win = "input", height = 1, border = true, title = "{title} {live} {flags}", title_pos = "center" },
			},
			{ win = "preview", title = "{preview:Preview}", width = 0.45, border = true, title_pos = "center" },
		},
	},
	select = {
		hidden = { "preview" },
		layout = {
			width = 0.5, min_width = 80, max_width = 100, height = 0.4, min_height = 2,
			box = "vertical", border = true, title = "{title}", title_pos = "center",
			{ win = "input", height = 1, border = "bottom" },
			{ win = "list", border = "none" },
			{ win = "preview", title = "{preview}", height = 0.4, border = "top" },
		},
	},
	dropdown = {
		layout = {
			row = 1, width = 0.4, min_width = 80, height = 0.8, border = "none", box = "vertical",
			{ win = "preview", title = "{preview}", height = 0.4, border = true },
			{ box = "vertical", border = true, title = "{title} {live} {flags}", title_pos = "center",
				{ win = "input", height = 1, border = "bottom" },
				{ win = "list", border = "none" },
			},
		},
	},
	ivy = {
		layout = {
			box = "vertical", row = -1, width = 0, height = 0.4, border = "top",
			title = " {title} {live} {flags}", title_pos = "left",
			{ win = "input", height = 1, border = "bottom" },
			{ box = "horizontal",
				{ win = "list", border = "none" },
				{ win = "preview", title = "{preview}", width = 0.6, border = "left" },
			},
		},
	},
	-- Rex cannot draw inside another terminal block, so the preview goes next
	-- to the list, as in ivy.
	ivy_split = {
		preset = "ivy",
		layout = { position = "bottom" },
	},
	sidebar = {
		layout = {
			width = 40, min_width = 40, height = 0, position = "left", border = "none", box = "vertical",
			{ win = "input", height = 1, border = true, title = "{title} {live} {flags}", title_pos = "center" },
			{ win = "list", border = "none" },
			{ win = "preview", title = "{preview}", height = 0.4, border = "top" },
		},
	},
}

-- The rex preset matches the look of the Rex app. It has no lines, because Rex
-- already draws a frame around the picker. Instead, the list and the preview
-- are two shaded cards. The header of the preview lines up with the input, and
-- its text lines up with the first row of the list.
--
-- A cell is about twice as high as it is wide, and Rex adds about one column of
-- padding at each side. The gap of two columns therefore looks as wide as the
-- space around the cards.
M.presets.rex = {
	flat = true, prompt = "❯ ",
	layout = {
		box = "horizontal", width = 0.7, min_width = 100, height = 0.7, border = "pad", gap = 2,
		{ box = "vertical", border = "pad", fill = "card",
			{ win = "input", height = 2, border = "hpad" },
			{ win = "list", border = "none" },
			{ win = "status", height = 2, border = "hpad" },
		},
		{ win = "preview", width = 0.5, border = "pad", fill = "card", header = "{preview}" },
	},
}
M.presets.bottom = { preset = "ivy", layout = { row = -1 } }
M.presets.top = { preset = "ivy", layout = { row = 0, border = "bottom", { border = "bottom" } } }
M.presets.left = { preset = "sidebar" }
M.presets.right = { preset = "sidebar", layout = { position = "right" } }

-- The presets that cycle_layout steps through, in order. The layouts option of
-- setup replaces this list.
M.cycle = { "default", "vertical", "ivy", "telescope", "dropdown", "vscode", "sidebar", "rex" }

-- default_preset picks the preset to use if none is set. It returns "default"
-- for windows of 120 columns or more, and "vertical" for narrower ones.
function M.default_preset(c)
	return (c.cols or 0) >= 120 and "default" or "vertical"
end

local function is_list(t)
	return type(t) == "table" and (t[1] ~= nil or next(t) == nil)
end

-- copy returns a deep copy of v.
local function copy(v)
	if type(v) ~= "table" then return v end
	local out = {}
	for k, x in pairs(v) do out[k] = copy(x) end
	return out
end
M.copy = copy

-- merge returns a with the values of b on top. It merges nested tables, and
-- merges lists by index.
local function merge(a, b)
	if type(a) ~= "table" or type(b) ~= "table" then return copy(b) end
	local out = copy(a)
	for k, v in pairs(b) do
		if type(v) == "table" and type(out[k]) == "table" and not (k == "hidden") then
			out[k] = merge(out[k], v)
		else
			out[k] = copy(v)
		end
	end
	return out
end
M.merge = merge

-- resolve(spec, ctx, presets) returns the complete layout for a layout option.
-- The spec is a preset name, a table with a preset and changes to it, or a
-- function(ctx) that returns either. ctx is { cols, rows }. The result has
-- this form:
--
--   { layout = tree, hidden = {...}, reverse = bool, flat = bool, prompt = text }
--
-- flat selects a simpler look. The current row has a highlight but no marker,
-- messages such as "No results" are in the middle of the list, and the input
-- shows the title while it is empty.
--
-- prompt is the text before the input. The prompt option of setup or of a
-- source overrides it.
function M.resolve(spec, ctx, presets)
	presets = presets or M.presets
	ctx = ctx or {}
	local depth = 0
	local function go(s)
		depth = depth + 1
		if depth > 10 then error("rexide: layout presets extend each other in a loop", 0) end
		if type(s) == "function" then s = s(ctx) end
		if s == nil then s = M.default_preset end
		if type(s) == "function" then s = s(ctx) end
		if type(s) == "string" then
			local p = presets[s] or M.presets[s]
			if not p then error("rexide: no layout preset " .. s, 0) end
			return go(p)
		end
		local base = {}
		local p = s.preset
		if type(p) == "function" then p = p(ctx) end
		if p then base = go(p) end
		local own = copy(s)
		own.preset = nil
		return merge(base, own)
	end
	local out = go(spec)
	out.layout = out.layout or {}
	return out
end

-- axis converts a size to cells and applies the minimum and maximum. The rules
-- for sizes are at the top of this file. If v is nil, the size is the total.
local function axis(v, total, minv, maxv)
	local n
	if v == nil or v == 0 then n = total
	elseif v < 1 then n = math.floor(total * v + 0.5)
	else n = v end
	if minv then n = math.max(n, minv) end
	if maxv then n = math.min(n, maxv) end
	return math.max(1, math.min(n, total))
end

-- kids returns the children of a box. They are in the list part of the table,
-- or in its children field if the layout came through JSON.
local function kids(node)
	if node.children then return node.children end
	local out = {}
	for i, c in ipairs(node) do out[i] = c end
	if #out == 0 then
		-- JSON may turn a list into an object such as { ["1"] = ..., ["2"] =
		-- ... }.
		local i = 1
		while node[tostring(i)] ~= nil do
			out[i] = node[tostring(i)]
			i = i + 1
		end
	end
	return out
end
M.kids = kids

-- wire(l) returns a layout in a form that JSON can represent. JSON tables
-- cannot have both named fields and list items, so the children of each box
-- move to a children field.
function M.wire(l)
	local function go(node)
		local out = {}
		for k, v in pairs(node) do
			if type(k) ~= "number" and k ~= "children" then out[k] = copy(v) end
		end
		if not node.win then
			local ch = {}
			for i, c in ipairs(kids(node)) do ch[i] = go(c) end
			out.children = ch
		end
		return out
	end
	local out = copy(l)
	out.layout = go(l.layout or {})
	return out
end

-- name(spec, ctx) returns the name of the preset that a layout option refers
-- to. It returns nil for a custom layout.
function M.name(spec, ctx)
	if spec == nil then spec = M.default_preset end
	for _ = 1, 10 do
		if type(spec) == "function" then spec = spec(ctx or {}) end
		if type(spec) == "string" then return spec end
		if type(spec) ~= "table" or spec.preset == nil or spec.layout ~= nil then return nil end
		spec = spec.preset
	end
end

-- placement(l, cols, rows) returns the position of the picker in a window of
-- cols by rows cells. l is a resolved layout. The result is one of these:
--
--   { kind = "float", x, y, w, h }        in cells, starting from 0
--   { kind = "split", position, size }    position is left, right, top or bottom
function M.placement(l, cols, rows)
	local t = l.layout
	cols, rows = math.max(cols or 120, 10), math.max(rows or 40, 5)
	if t.position and t.position ~= "float" then
		local horizontal = t.position == "left" or t.position == "right"
		local size = horizontal and axis(t.width, cols, t.min_width, t.max_width)
			or axis(t.height, rows, t.min_height, t.max_height)
		return { kind = "split", position = t.position, size = size, total = horizontal and cols or rows }
	end
	-- A fullscreen layout ignores all other sizes.
	if l.fullscreen or t.fullscreen then return { kind = "float", x = 0, y = 0, w = cols, h = rows } end
	local w = axis(t.width, cols, t.min_width, t.max_width)
	local h = axis(t.height, rows, t.min_height, t.max_height)
	local x = t.col
	if x == nil then x = math.floor((cols - w) / 2)
	elseif x < 0 then x = cols - w + x + 1
	elseif x < 1 and x > 0 then x = math.floor(cols * x) end
	local y = t.row
	if y == nil then y = math.floor((rows - h) / 2)
	elseif y < 0 then y = rows - h + y + 1
	elseif y < 1 and y > 0 then y = math.floor(rows * y) end
	x = math.max(0, math.min(x, cols - w))
	y = math.max(0, math.min(y, rows - h))
	return { kind = "float", x = x, y = y, w = w, h = h }
end

-- bounds(p, cols, rows) converts the placement of a float to the bounds of a
-- Rex layer, which are fractions of the window.
function M.bounds(p, cols, rows)
	return { p.x / cols, p.y / rows, p.w / cols, p.h / rows }
end

-- edges returns the number of cells that a border uses at the top, bottom,
-- left and right, and whether it is drawn as a line.
local function edges(border)
	if border == nil or border == false or border == "none" or border == "" then return 0, 0, 0, 0, false end
	if border == true or border == "rounded" or border == "single" or border == "double"
		or border == "solid" or border == "bold" then
		return 1, 1, 1, 1, true
	end
	if border == "top_bottom" then return 1, 1, 0, 0, true end
	-- A shadow falls to the right of the box and below it.
	if border == "shadow" then return 0, 1, 0, 1, true end
	if border == "top" then return 1, 0, 0, 0, true end
	if border == "bottom" then return 0, 1, 0, 0, true end
	if border == "left" then return 0, 0, 1, 0, true end
	if border == "right" then return 0, 0, 0, 1, true end
	if border == "pad" then return 1, 1, 1, 1, false end
	if border == "hpad" then return 0, 0, 1, 1, false end
	if border == "vpad" then return 1, 1, 0, 0, false end
	return 1, 1, 1, 1, true
end
M.edges = edges

-- The characters of each border style.
local styles = {
	rounded = { tl = "╭", tr = "╮", bl = "╰", br = "╯", h = "─", v = "│" },
	single = { tl = "┌", tr = "┐", bl = "└", br = "┘", h = "─", v = "│" },
	double = { tl = "╔", tr = "╗", bl = "╚", br = "╝", h = "═", v = "║" },
	bold = { tl = "┏", tr = "┓", bl = "┗", br = "┛", h = "━", v = "┃" },
	-- A "solid" border is a frame of blank cells with a background colour.
	solid = { tl = " ", tr = " ", bl = " ", br = " ", h = " ", v = " " },
	shadow = { tl = " ", tr = "▖", bl = "▝", br = "▘", h = "▀", v = "▌" },
}

-- chars(border) returns the characters that draw a border. Borders without a
-- style of their own, such as "top", use the rounded characters.
function M.chars(border)
	return styles[border] or styles.rounded
end

local function hidden_set(l, extra)
	local h = {}
	for _, w in ipairs(l.hidden or {}) do h[w] = true end
	for w, on in pairs(extra or {}) do h[w] = on or nil end
	return h
end

-- prune removes hidden windows, and any boxes that are left empty.
local function prune(node, hidden)
	if node.win then
		if hidden[node.win] then return nil end
		return node
	end
	local out = {}
	for k, v in pairs(node) do
		if type(k) ~= "number" and k ~= "children" and not tostring(k):match("^%d+$") then out[k] = v end
	end
	for _, child in ipairs(kids(node)) do
		local c = prune(child, hidden)
		if c then out[#out + 1] = c end
	end
	if #out == 0 then return nil end
	return out
end

-- compute(l, w, h, opts) returns the boxes to draw for a resolved layout in a
-- frame of w by h cells. Each box has this form, with positions that start
-- from 1:
--
--   { win = name or nil, x, y, w, h,       the area inside the border
--     outer = { x, y, w, h },              the area with the border
--     border, title, title_pos, edges = { top, bottom, left, right },
--     fill,                                the style that fills the box, or nil
--     background,                          the fill behind the content, or nil
--     header, header_y }                   the header and its row
--
-- fill is the name of a style. Its background covers the whole box, including
-- the border. background is the box's own fill, or else that of the nearest box
-- around it that has one.
--
-- A header takes two rows from the window: one for its text and a blank one
-- below. If there is no room for them, header_y is nil.
--
-- opts.hidden hides more windows, as in { preview = true }.
function M.compute(l, w, h, opts)
	opts = opts or {}
	local root = prune(l.layout, hidden_set(l, opts.hidden))
	local out = {}
	if not root then return out end
	local function place(node, x, y, bw, bh, background)
		local t, b, lft, r, drawn = edges(node.border)
		-- Leave out the border if the box is too small for it.
		if bw <= lft + r or bh <= t + b then t, b, lft, r, drawn = 0, 0, 0, 0, false end
		local box_dir = node.box
		local header_h = node.header and bh - t - b > 2 and 2 or 0
		local box = {
			win = node.win, outer = { x = x, y = y, w = bw, h = bh },
			x = x + lft, y = y + t + header_h, w = bw - lft - r, h = bh - t - b - header_h,
			fill = node.fill, background = node.fill or background,
			header = node.header, header_y = header_h > 0 and y + t or nil,
			border = drawn and node.border or nil, edges = { t, b, lft, r },
			title = node.title, title_pos = node.title_pos,
			footer = node.footer, footer_pos = node.footer_pos,
		}
		out[#out + 1] = box
		if node.win then return end
		local gap = node.gap or 0
		node = kids(node)
		local horizontal = box_dir == "horizontal"
		local total = (horizontal and box.w or box.h) - gap * (#node - 1)
		-- Give the children with a fixed size their space first, including
		-- their borders. The others share the rest.
		local sizes, flex, used = {}, {}, 0
		for i, child in ipairs(node) do
			local v = horizontal and child.width or child.height
			if v and v ~= 0 then
				local et, eb, el, er = edges(child.border)
				local extra = horizontal and (el + er) or (et + eb)
				local n
				if v < 1 then n = math.floor(total * v + 0.5) else n = v + extra end
				sizes[i] = n
				used = used + n
			else
				flex[#flex + 1] = i
			end
		end
		local left = math.max(0, total - used)
		for k, i in ipairs(flex) do
			local share = math.floor(left / (#flex - k + 1))
			sizes[i] = share
			left = left - share
		end
		-- The children must not take more than the box has.
		local sum = 0
		for i = 1, #node do sum = sum + sizes[i] end
		local over = sum - total
		for i = #node, 1, -1 do
			if over <= 0 then break end
			local cut = math.min(over, math.max(0, sizes[i] - 1))
			sizes[i] = sizes[i] - cut
			over = over - cut
		end
		local pos = horizontal and box.x or box.y
		for i, child in ipairs(node) do
			if horizontal then
				place(child, pos, box.y, sizes[i], box.h, box.background)
			else
				place(child, box.x, pos, box.w, sizes[i], box.background)
			end
			pos = pos + sizes[i] + gap
		end
	end
	place(root, 1, 1, w, h)
	return out
end

-- find(boxes, name) returns the box of a window in the result of compute.
function M.find(boxes, name)
	for _, b in ipairs(boxes) do
		if b.win == name then return b end
	end
end

-- title(s, vars) fills in the tokens of a title or footer: {title}, {live},
-- {flags}, {layout}, {preview} and {preview:Fallback}. vars has a field for
-- each token. live is a boolean, and the others are strings.
function M.title(s, vars)
	if not s then return nil end
	local out = s:gsub("{(%w+):?([^}]*)}", function(k, fallback)
		if k == "title" then return vars.title or "" end
		if k == "live" then return vars.live and "live" or "" end
		if k == "flags" then return vars.flags or "" end
		if k == "layout" then return vars.layout or "" end
		if k == "preview" then
			local p = vars.preview
			if p == nil or p == "" then p = fallback end
			return p or ""
		end
		return ""
	end)
	out = out:gsub("%s+", " "):gsub("^%s+", ""):gsub("%s+$", "")
	if out == "" then return nil end
	return " " .. out .. " "
end

M.is_list = is_list
return M
