-- The theme, and the drawing code that the picker block and the preview block
-- share.

local M = {}
local width = rex.text.width
local unpack = table.unpack or unpack

-- The default styles, by name. The theme option of setup replaces them one by
-- one. A number is a colour in the terminal's palette. Rex sets the palette
-- from its theme, so the picker matches the theme.
local grey = 8
local highlight = { light = 252, dark = 237 }
local theme = {
	match = { fg = 3, bold = true },
	dir = { fg = grey },
	file = {},
	dim = { fg = grey },
	line = { fg = 3 },
	mark = { fg = 2 },
	icon = {},
	added = { fg = 2 },
	modified = { fg = 3 },
	deleted = { fg = 1 },
	untracked = { fg = 6 },
	title = { fg = 4, bold = true },
	prompt = { fg = 5, bold = true },
	counter = { fg = grey },
	hint = { fg = grey },
	target = { fg = 4 },
	selected = { bg = highlight },
	marked = { fg = 2, bold = true },
	cursorline = { bg = highlight },
	linenr = { fg = grey },
	notice = { fg = 3, bold = true },
}

-- A cache of the styles that style returns.
local styles = {}

-- style(theme, name, fg, bold, bg) returns a function that styles text. name is
-- the name of a style in the theme.
--
-- The other arguments are optional. fg is a colour that replaces the one from
-- the style, and bold makes the text bold. bg is the name of another style
-- whose background to use, such as "selected".
function M.style(theme, name, fg, bold, bg)
	local base = theme[name or ""] or {}
	local key = (name or "") .. "|" .. (fg or "") .. "|" .. (bold and "b" or "") .. "|" .. (bg or "")
	local s = styles[key]
	if s then return s end
	s = rex.tui.style({
		-- The server sends a palette colour as a string, such as "4".
		fg = tonumber(fg) or fg or base.fg, bg = (theme[bg] or base).bg,
		bold = bold or base.bold, dim = base.dim, italic = base.italic,
	})
	styles[key] = s
	return s
end

-- themed() returns the default styles with the ones from setup on top.
function M.themed()
	local t = {}
	for k, v in pairs(theme) do t[k] = v end
	for k, v in pairs(rex.settings.theme or {}) do t[k] = v end
	return t
end

-- trunc(s, w) cuts s to a width of at most w cells.
function M.trunc(s, w)
	if w <= 0 then return "" end
	if width(s) <= w then return s end
	return rex.text.truncate(s, w)
end

-- span(theme, sp, bg) returns the styled text of a span from the server. A span
-- is { t = text, s = style name, fg = colour, b = bold }. bg is as for style.
function M.span(theme, sp, bg)
	return M.style(theme, sp.s, sp.fg, sp.b, bg)(sp.t)
end

-- preview(frame, theme, pv) draws a preview from the server, so that it fills
-- the frame.
function M.preview(frame, theme, pv)
	local numbers = pv.kind == "file"
	local nw = 0
	if numbers then nw = #tostring((pv.first or 1) + #pv.lines) + 1 end
	for i, line in ipairs(pv.lines) do
		if i > frame.height then break end
		local n = (pv.first or 1) + i - 1
		local focus = pv.focus and pv.focus == n
		local sel = focus and "cursorline" or nil
		local parts = {}
		if numbers then
			local s = tostring(n)
			parts[1] = M.style(theme, "linenr", nil, nil, sel)(string.rep(" ", nw - 1 - #s) .. s .. " ")
		end
		-- The server cuts each line to the width of the frame, but the line
		-- numbers use nw cells of it.
		local used = nw
		for _, sp in ipairs(line) do
			local room = frame.width - used
			if room <= 0 then break end
			if width(sp.t) > room then sp = { t = M.trunc(sp.t, room), s = sp.s, fg = sp.fg, b = sp.b } end
			parts[#parts + 1] = M.span(theme, sp, sel)
			used = used + width(sp.t)
		end
		if focus and used < frame.width then parts[#parts + 1] = M.style(theme, "", nil, nil, sel)(string.rep(" ", frame.width - used)) end
		if #parts > 0 then frame:print(1, i, unpack(parts)) end
	end
end

return M
