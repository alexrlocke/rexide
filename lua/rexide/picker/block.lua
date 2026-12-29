-- The picker block, dev.rexide.picker.
--
-- The block draws the rows and preview lines that the server sends, and turns
-- keys into queries and actions. The layout module decides where each window
-- goes. A short list of items is filtered here, without the server.
--
-- The config module (rexide.picker) opens the block with one option, config.
-- It is a JSON object that holds the resolved spec, layout, keys, origin and
-- adapter hint.
--
-- When the user chooses items, the block passes them to the action
-- rexide_picker_deliver. That action sends them to the app registered for the
-- block, or to an adapter if there is none.
--
-- The action cycle_target changes where the items open: in the app under the
-- picker, in a new editor, or in a running one. If several editors are running,
-- the block lists them in place of the items. See open_chooser.

local layout = require("rexide.picker.layout")
local keymod = require("rexide.picker.keys")
local focus = require("rexide.picker.focus")
local channel = require("rexide.picker.channel")
local fuzzy = require("rexide.picker.fuzzy")

local now = rex.time.monotonic
local unpack = table.unpack or unpack
local width = rex.text.width

local function log(...)
	local t = {}
	for i = 1, select("#", ...) do t[#t + 1] = tostring(select(i, ...)) end
	io.stderr:write("rexide: " .. table.concat(t, " ") .. "\n")
end

-- debug_on enables the timing log. It is set when $REXIDE_DIR/debug exists.
-- This is checked in create, because draw may not read files.
local debug_on = false
local function check_debug()
	local dir = os.getenv("REXIDE_DIR") or ((os.getenv("XDG_RUNTIME_DIR") or "/tmp") .. "/rexide")
	debug_on = rex.fs.exists(dir .. "/debug")
end
local function dlog(...)
	if debug_on then log(...) end
end

-- The connection to the server. All picker blocks share one.
local shared = { ch = nil }
-- The queries typed for each source, newest last.
local history = {}

-- The tabs that were opened for a new editor, by window ID. Each entry is
-- { session, origin, client, active }: origin is the block that the pick was
-- made over, client is the app that made it, and active is whether the user is
-- in the tab.
local editor_tabs = {}

-- When a tab closes, Rex shows the tab next to it. If the user was in an
-- editor's tab, move the focus back to the block they picked from. This is not
-- in the config module, because only a plugin's file can listen for events.
rex.on("session_view_changed", function(ctx, ev)
	local session = ev.session_id or ctx.session_id
	local view
	for id, tab in pairs(editor_tabs) do
		if tab.session == session then
			view = view or rex.call("session.view", { session_id = session }) or {}
			local open = false
			for _, w in ipairs(view.windows or {}) do open = open or w.window_id == id end
			if open then
				tab.active = view.active_window_id == id
			else
				editor_tabs[id] = nil
				if tab.active then focus.block(session, tab.origin, tab.client) end
			end
		end
	end
end)

-- The default styles, by name. The theme option of setup replaces them one by
-- one. A number is a colour in the terminal's palette. Rex sets the palette
-- from its theme, so the picker matches the theme.
local grey = 8
local highlight = { light = 252, dark = 237 }
local theme_default = {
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
	border = { fg = grey },
	-- The background of a "solid" border.
	solid = { bg = highlight },
	-- The colour of a "shadow" border.
	shadow = { fg = 0 },
	footer = { fg = grey },
	title = { fg = 4, bold = true },
	prompt = { fg = 5, bold = true },
	counter = { fg = grey },
	hint = { fg = grey },
	selected = { bg = highlight },
	cursor = { fg = 5, bold = true },
	marked = { fg = 2, bold = true },
	cursorline = { bg = highlight },
	-- The background of the cards in the rex layout.
	card = { bg = { light = 255, dark = 0 } },
	header = { bold = true },
	linenr = { fg = grey },
	notice = { fg = 3, bold = true },
}

-- The name of the style that fills the box being drawn, or nil if the box shows
-- the terminal's own background. draw sets it before it draws each box.
local background

-- A cache of the styles that style returns.
local styles = {}

-- style returns the style called name from the theme. fg and bold override its
-- colour and weight. bg is the name of another style to take the background
-- from, such as "selected". Without bg, text that has no background of its own
-- gets the background of the box.
local function style(theme, name, fg, bold, bg)
	local base = theme[name or ""] or {}
	bg = bg or not base.bg and background or nil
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

-- region returns a part of frame. Its top left cell is x, y, which start from
-- 1, and it is w cells wide and h cells high.
local function region(frame, x, y, w, h)
	local f = frame
	if y > 1 then local _, rest = f:cut_top(y - 1) f = rest end
	if h < f.height then f = f:cut_top(h) end
	if x > 1 then local _, rest = f:cut_left(x - 1) f = rest end
	if w < f.width then f = f:cut_left(w) end
	return f
end

local function trunc(s, w)
	if w <= 0 then return "" end
	if width(s) <= w then return s end
	return rex.text.truncate(s, w)
end

local function decode(s)
	local ok, v = pcall(rex.json.decode, s)
	if ok then return v end
end

-- C returns the picker's state. It is kept in self.cache, because Rex saves
-- self.state as JSON.
local function C(self) return self.cache end

local function connect(c)
	if shared.ch then return shared.ch end
	local o = c.o
	local ch, err = channel.connect({
		bin = o.bin, version = o.version, name = "picker",
		start = function(replace) rex.invoke("rexide_picker_start", { replace = replace }) end,
	})
	if not ch then return nil, err end
	shared.ch = ch
	return ch
end

local function call(c, method, params)
	local ch, err = connect(c)
	if not ch then return nil, err end
	return ch:call(method, params)
end

-- list_box returns the box of the list from the last draw.
local function list_box(c)
	return c.boxes and layout.find(c.boxes, "list")
end

local function list_rows(c)
	local b = list_box(c)
	return b and math.max(b.h, 1) or 20
end

-- list_width returns the width available for the text of a row. This is the
-- width of the box without the gutter, the selection mark and a space.
local function list_width(c)
	local b = list_box(c)
	return b and math.max(b.w - 3, 10) or 78
end

-- local_query filters the block's own list of items.
local function local_query(c)
	local q = c.field.text
	local texts = c.local_texts
	local res = fuzzy.filter(texts, q)
	c.local_res = res
	c.matched, c.total, c.loading, c.partial = #res, #texts, false, false
	c.rows_off = 0
	c.rows = {}
	local w = list_width(c)
	for n, r in ipairs(res) do
		if n > 500 then break end
		local it = c.local_items[r[1]]
		local text = it.label or it.text or ""
		local marks = {}
		for _, p in ipairs(r[3]) do marks[p] = true end
		local spans, run, marked = {}, {}, false
		local function flush()
			if #run > 0 then
				spans[#spans + 1] = { t = table.concat(run), s = marked and "match" or "" }
				run = {}
			end
		end
		for i = 1, #text do
			local m = marks[i] or false
			if m ~= marked then flush() marked = m end
			run[#run + 1] = text:sub(i, i)
		end
		flush()
		if it.detail and it.detail ~= "" then spans[#spans + 1] = { t = "  " .. it.detail, s = "dim" } end
		-- Cut the row to the width of the list.
		local used, out = 0, {}
		for _, sp in ipairs(spans) do
			local sw = width(sp.t)
			if used + sw > w then sp.t = trunc(sp.t, w - used) out[#out + 1] = sp break end
			out[#out + 1] = sp
			used = used + sw
		end
		c.rows[n] = { i = n - 1, s = out, sel = c.local_sel[r[1]] }
	end
end

-- query asks the server for the rows around the cursor. The wait argument is a
-- time in milliseconds. It lets a list that is still loading finish first, so
-- that the frame after a key press can show results.
local function query(self, wait)
	local c = C(self)
	if c.local_items then
		local_query(c)
		return
	end
	if not c.id then return end
	local h = list_rows(c)
	local off = math.max(0, c.top - h)
	local t0 = now()
	local p, err = call(c, "picker.query", {
		id = c.id, query = c.field.text, offset = off, limit = h * 3, width = list_width(c), wait = wait,
	})
	if not p then
		c.note = tostring(err)
		return
	end
	c.rows_off, c.rows = off, p.rows or {}
	c.matched, c.total = p.matched or 0, p.total or 0
	c.loading, c.partial = p.loading, p.partial
	c.note = p.note ~= "" and p.note or nil
	if p.state then c.st = p.state end
	c.cursor = math.max(0, math.min(c.cursor, c.matched - 1))
	dlog(("lat query=%q matched=%d total=%d loading=%s partial=%s server_us=%d roundtrip_ms=%.2f"):format(
		c.field.text, c.matched, c.total, tostring(p.loading), tostring(p.partial), p.us or 0, (now() - t0) * 1000))
	if (p.loading or p.partial) and not c.polling then
		c.polling = true
		self:after(0.02, function()
			c.polling = false
			if c.closed then return end
			query(self)
			self:redraw()
		end)
	end
end

-- scroll keeps the cursor visible. c.top is the position of the first visible
-- row.
local function scroll(c)
	local h = list_rows(c)
	if c.cursor < c.top then c.top = c.cursor end
	if c.cursor >= c.top + h then c.top = c.cursor - h + 1 end
	c.top = math.max(0, math.min(c.top, math.max(0, c.matched - h)))
end

local function needs_rows(c)
	if c.local_items then return false end
	local h = list_rows(c)
	return c.top < c.rows_off or c.top + h > c.rows_off + #c.rows and c.rows_off + #c.rows < c.matched
end

local function preview_visible(c)
	return c.boxes and layout.find(c.boxes, "preview") ~= nil
end

-- pv_key returns a key for the preview that should be visible now. It includes
-- the text of the row, because another item can move to the same position when
-- the results change.
local function pv_key(c)
	local r = c.rows[c.cursor - c.rows_off + 1]
	local t = {}
	for _, sp in ipairs(r and r.s or {}) do t[#t + 1] = sp.t end
	return c.cursor .. "|" .. table.concat(t) .. "|" .. c.pv_top
end

-- fetch_preview requests the preview for the item under the cursor, unless it
-- is already shown. It needs the size of the window, so it does nothing before
-- the first draw.
local function fetch_preview(self)
	local c = C(self)
	if c.closed or not preview_visible(c) or c.local_items then return end
	local key = pv_key(c)
	if c.pv_for == key and not c.pv_pending then return end
	local b = layout.find(c.boxes, "preview")
	if c.matched == 0 then
		c.pv, c.pv_for, c.pv_pending = nil, key, false
		return
	end
	local t0 = now()
	local pv = call(c, "picker.preview", { id = c.id, pos = c.cursor, width = b.w, height = b.h, top = c.pv_top })
	dlog(("lat preview pos=%d pending=%s server_us=%d roundtrip_ms=%.2f"):format(c.cursor, tostring(pv and pv.pending), pv and pv.us or 0, (now() - t0) * 1000))
	c.pv, c.pv_for, c.pv_pending = pv, key, pv and pv.pending
	if pv and pv.pending and not c.pv_retry then
		-- bat is still colouring the file, so ask again soon. Rex may delay a
		-- redraw from a timer by up to a second when no client is attached.
		-- Keys do not depend on this timer, because they fetch the preview
		-- themselves.
		c.pv_retry = true
		self:after(0.05, function()
			c.pv_retry = false
			if c.closed then return end
			c.pv_pending = true
			fetch_preview(self)
			self:redraw()
		end)
	end
end

-- want_preview fetches the preview if a draw finds that it is out of date.
-- This happens after a resize, or when a timer brings new rows.
local function want_preview(self)
	local c = C(self)
	if not preview_visible(c) or c.local_items then return end
	if c.pv_for == pv_key(c) and not c.pv_pending then return end
	if c.pv_scheduled then return end
	c.pv_scheduled = true
	self:after(0, function()
		c.pv_scheduled = false
		if c.closed then return end
		fetch_preview(self)
		self:redraw()
	end)
end

-- How long a query from a key press waits for a list that is loading, in
-- milliseconds.
local KEY_WAIT = 25

-- settle fetches the rows and the preview that the next frame needs. Rex draws
-- immediately after a key press, but may delay a redraw from a timer. For that
-- reason, a key press fetches everything before it returns.
local function settle(self)
	local c = C(self)
	if c.closed or not c.boxes then return end
	scroll(c)
	if needs_rows(c) then query(self) end
	fetch_preview(self)
end

local function flags_text(c)
	local st = c.st or {}
	local f = {}
	if st.hidden then f[#f + 1] = "hidden" end
	if st.ignored then f[#f + 1] = "ignored" end
	if st.follow then f[#f + 1] = "follow" end
	if st.can_live and st.regex == false then f[#f + 1] = "fixed" end
	if st.can_live and not st.live and st.search and st.search ~= "" then f[#f + 1] = "/" .. st.search .. "/" end
	if (st.selected or 0) > 0 then f[#f + 1] = st.selected .. " selected" end
	return table.concat(f, " ")
end

-- draw_shadow draws a "shadow" border. It uses half blocks along the right
-- side and the bottom, and starts half a cell in from the corner.
local function draw_shadow(frame, c, o)
	local ss = style(c.theme, "shadow")
	local ch = layout.chars("shadow")
	for y = o.y, o.y + o.h - 2 do
		frame:print(o.x + o.w - 1, y, ss(y == o.y and ch.tr or ch.v))
	end
	if o.w >= 2 then
		frame:print(o.x, o.y + o.h - 1, ss(ch.bl .. string.rep(ch.h, o.w - 2) .. ch.br))
	end
end

-- place_label draws a title or footer in row y of the box o. The pos argument
-- is "left", "center" or "right".
local function place_label(frame, c, o, y, text, pos, name)
	text = trunc(text, math.max(0, o.w - 4))
	local tw = width(text)
	local x = o.x + 1
	if pos == "center" then x = o.x + math.floor((o.w - tw) / 2)
	elseif pos == "right" then x = o.x + o.w - tw - 1 end
	frame:print(x, y, style(c.theme, name)(text))
end

local function draw_border(frame, c, b, vars)
	local t, bt, l, r = b.edges[1], b.edges[2], b.edges[3], b.edges[4]
	local o = b.outer
	if b.fill then
		local blank = style(c.theme, "", nil, nil, b.fill)(string.rep(" ", o.w))
		for y = o.y, o.y + o.h - 1 do frame:print(o.x, y, blank) end
	end
	local bs = style(c.theme, b.border == "solid" and "solid" or "border")
	local ch = layout.chars(b.border)
	if b.border == "shadow" then
		draw_shadow(frame, c, o)
	elseif b.border then
		if t == 1 then
			local line = (l == 1 and ch.tl or "") .. string.rep(ch.h, math.max(0, o.w - l - r)) .. (r == 1 and ch.tr or "")
			frame:print(o.x, o.y, bs(line))
		end
		if bt == 1 then
			local line = (l == 1 and ch.bl or "") .. string.rep(ch.h, math.max(0, o.w - l - r)) .. (r == 1 and ch.br or "")
			frame:print(o.x, o.y + o.h - 1, bs(line))
		end
		for y = o.y + t, o.y + o.h - 1 - bt do
			if l == 1 then frame:print(o.x, y, bs(ch.v)) end
			if r == 1 then frame:print(o.x + o.w - 1, y, bs(ch.v)) end
		end
	end
	-- The title goes on the top border and the footer on the bottom one.
	local title = layout.title(b.title, vars)
	if title and t == 1 then place_label(frame, c, o, o.y, title, b.title_pos, "title") end
	local footer = layout.title(b.footer, vars)
	if footer and bt == 1 and b.border ~= "shadow" then
		place_label(frame, c, o, o.y + o.h - 1, footer, b.footer_pos, "footer")
	end
end

local function span_styled(c, sp, sel)
	return style(c.theme, sp.s, sp.fg, sp.b, sel)(sp.t)
end

-- hint_text returns the footer text that says what Enter does.
local function hint_text(c)
	if c.back then return "⏎ open → this editor" end
	if c.target == "new" then
		if not c.targets.new then return c.targets.no_editor end
		return "⏎ open → new " .. c.targets.new.name
	end
	if c.target == "running" then
		local list = c.targets.running
		if #list == 1 then return "⏎ open → " .. list[1].title end
		return "⏎ open → running editor (" .. #list .. ")…"
	end
	return c.o.hint or ""
end

-- count_text returns the number of matches and the number of items, as in
-- "3/120". It starts with "…" while the list is loading.
local function count_text(c)
	return (c.loading and "… " or "") .. c.matched .. "/" .. c.total
end

-- draw_status draws the status line in the bottom row of its window. The hint,
-- or a notice, is on the left. The active modes, the keys and the count are on
-- the right. If there is not enough room, it leaves out the keys, and then cuts
-- the hint.
local function draw_status(frame, c, b, vars)
	local keys = {}
	-- add adds the first ctrl key that runs an action, as in "^O preview". It
	-- adds nothing if the action has no such key.
	local function add(action, name)
		for _, it in ipairs(keymod.list(c.keys)) do
			local ch = it[2] == action and it[1]:match("^ctrl%+(.)$")
			if ch then keys[#keys + 1] = "^" .. ch:upper() .. " " .. name return end
		end
	end
	if not c.local_items then add("toggle_preview", "preview") end
	add("help", "keys")
	local modes = layout.title("{live} {flags}", vars)
	local count = (modes and modes:sub(2) .. "  " or "") .. count_text(c)
	local y = b.y + b.h - 1
	local right = table.concat(keys, "  ") .. (#keys > 0 and "   " or "") .. count
	local hint = c.notice or hint_text(c)
	if width(hint) + 2 + width(right) > b.w then right = count end
	hint = trunc(hint, b.w - width(right) - 2)
	frame:print(b.x, y, style(c.theme, c.notice and "notice" or "hint")(hint))
	frame:print(b.x + math.max(0, b.w - width(right)), y, style(c.theme, "counter")(right))
end

local function draw_input(frame, c, b)
	local prompt = c.prompt or c.l.prompt or "> "
	local pw = width(prompt)
	-- The status window, if there is one, shows the hint and the count instead.
	local status = layout.find(c.boxes, "status")
	local count = status and "" or count_text(c)
	local hint = status and "" or c.notice or hint_text(c)
	-- Keep 12 cells for the query. If there is no room for the hint and the
	-- count, leave out the count, and then cut the hint.
	local room = b.w - pw - 12
	local right = count
	if hint ~= "" and width(hint) + 2 + width(count) < room then
		right = hint .. "  " .. count
	elseif hint ~= "" and room > 8 then
		right, count = trunc(hint, room - 1), ""
		hint = right
	end
	local rw = width(right)
	frame:print(b.x, b.y, style(c.theme, "prompt")(prompt))
	local fw = math.max(1, b.w - pw - rw - 1)
	local fr = region(frame, b.x + pw, b.y, fw, 1)
	fr:field(c.field)
	-- A field cannot take a style, so apply the background after drawing it.
	if background then fr:apply(style(c.theme, "")) end
	if c.l.flat and c.field.text == "" then
		-- Leave the first cell for the cursor.
		frame:print(b.x + pw + 1, b.y, style(c.theme, "dim")(trunc(c.title, fw - 1)))
	end
	local x = b.x + b.w - rw
	if right ~= count then
		frame:print(x, b.y, style(c.theme, c.notice and "notice" or "hint")(hint), style(c.theme, "counter")(count ~= "" and "  " .. count or ""))
	else
		frame:print(x, b.y, style(c.theme, "counter")(count))
	end
end

local function draw_help(frame, c, b)
	local items = keymod.list(c.keys)
	local y = b.y
	frame:print(b.x, y, style(c.theme, "title")("Keys"), style(c.theme, "dim")("  (any key closes this)"))
	y = y + 1
	local kw = 0
	for _, it in ipairs(items) do kw = math.max(kw, width(it[1])) end
	local cols = math.max(1, math.floor(b.w / (kw + 40)))
	local colw = math.floor(b.w / cols)
	local per = math.max(1, b.h - 1)
	for i, it in ipairs(items) do
		local col = math.floor((i - 1) / per)
		if col >= cols then break end
		local yy = y + (i - 1) % per
		local x = b.x + col * colw
		frame:print(x, yy, style(c.theme, "match")(it[1] .. string.rep(" ", kw - width(it[1]) + 1)),
			style(c.theme, "")(trunc(it[3], colw - kw - 2)))
	end
end

local function draw_list(frame, c, b)
	local h = b.h
	local reverse = c.l.reverse
	if c.matched == 0 then
		local msg = c.note or (c.loading and "Loading…" or (c.id or c.local_items) and "No results" or "Starting…")
		local x, y = b.x + 2, reverse and (b.y + h - 1) or b.y
		msg = trunc(msg, b.w - 2)
		if c.l.flat then
			x, y = b.x + math.floor((b.w - width(msg)) / 2), b.y + math.floor((h - 1) / 2)
		end
		frame:print(x, y, style(c.theme, "dim")(msg))
		return
	end
	for i = 0, h - 1 do
		local pos = c.top + i
		if pos >= c.matched then break end
		local y = reverse and (b.y + h - 1 - i) or (b.y + i)
		local r = c.rows[pos - c.rows_off + 1]
		local cur = pos == c.cursor
		local sel = cur and "selected" or nil
		local blank = style(c.theme, "", nil, nil, sel)(" ")
		local gutter = cur and not c.l.flat and style(c.theme, "cursor", nil, nil, sel)("▌") or blank
		local mark = (r and r.sel) and style(c.theme, "marked", nil, nil, sel)("●") or blank
		local parts = { gutter, mark, blank }
		local used = 3
		if r then
			for _, sp in ipairs(r.s or {}) do
				-- A flat layout marks the current row only with a highlight.
				-- Dim text is hard to read there, so use the normal colour.
				if cur and c.l.flat and (sp.s == "dir" or sp.s == "dim") then
					sp = { t = sp.t, s = "", fg = sp.fg, b = sp.b }
				end
				parts[#parts + 1] = span_styled(c, sp, sel)
				used = used + width(sp.t)
			end
		end
		if cur and used < b.w then parts[#parts + 1] = style(c.theme, "", nil, nil, sel)(string.rep(" ", b.w - used)) end
		frame:print(b.x, y, unpack(parts))
	end
end

local function draw_preview(frame, c, b, vars)
	local pv = c.pv
	local header = b.header_y and layout.title(b.header, vars)
	if header then
		-- layout.title adds a space at each end, which a header does not need.
		frame:print(b.x, b.header_y, style(c.theme, "header")(trunc(header:sub(2, -2), b.w)))
	end
	if not pv or not pv.lines then
		if c.matched == 0 then return end
		frame:print(b.x + 1, b.y, style(c.theme, "dim")("…"))
		return
	end
	local numbers = pv.kind == "file"
	local nw = 0
	if numbers then nw = #tostring((pv.first or 1) + #pv.lines) + 1 end
	for i, line in ipairs(pv.lines) do
		if i > b.h then break end
		local n = (pv.first or 1) + i - 1
		local focus = pv.focus and pv.focus == n
		local sel = focus and "cursorline" or nil
		local parts = {}
		if numbers then
			local s = tostring(n)
			parts[1] = style(c.theme, "linenr", nil, nil, sel)(string.rep(" ", nw - 1 - #s) .. s .. " ")
		end
		-- The server cuts each line to the width of the box, but the line
		-- numbers use nw cells of it.
		local used = nw
		for _, sp in ipairs(line) do
			local room = b.w - used
			if room <= 0 then break end
			if width(sp.t) > room then sp = { t = trunc(sp.t, room), s = sp.s, fg = sp.fg, b = sp.b } end
			parts[#parts + 1] = span_styled(c, sp, sel)
			used = used + width(sp.t)
		end
		if focus and used < b.w then parts[#parts + 1] = style(c.theme, "", nil, nil, sel)(string.rep(" ", b.w - used)) end
		if #parts > 0 then frame:print(b.x, b.y + i - 1, unpack(parts)) end
	end
end

-- place_boxes computes the position of each window in a block of w by h cells.
-- It returns true if the positions changed.
local function place_boxes(c, w, h)
	local key = w .. "x" .. h .. "|" .. tostring(c.hide_preview)
	c.w, c.h = w, h
	if key == c.boxes_key then return false end
	c.boxes = layout.compute(c.l, w, h, { hidden = { preview = c.hide_preview } })
	c.boxes_key = key
	dlog("boxes", #c.boxes, w, h, rex.json.encode(c.l):sub(1, 400))
	return true
end

local function draw(self, frame)

	local c = C(self)
	if c.failed then
		frame:print(1, 1, style(c.theme or theme_default, "deleted")("rexide: " .. c.failed))
		frame:print(1, 2, style(c.theme or theme_default, "dim")("esc closes · rexide doctor explains the setup"))
		return
	end
	local w, h = frame.width, frame.height
	local resized = place_boxes(c, w, h)
	scroll(c)
	-- draw may not call the server, so request the rows after it returns.
	if (resized or needs_rows(c)) and not c.requery then
		c.requery = true
		self:after(0, function()
			c.requery = false
			if c.closed then return end
			query(self)
			self:redraw()
		end)
	end
	local vars = {
		title = c.title, live = c.st and c.st.live and c.st.can_live, flags = flags_text(c),
		preview = c.pv and c.pv.title or nil, layout = c.layout_name,
	}
	for _, b in ipairs(c.boxes) do
		background = b.background
		draw_border(frame, c, b, vars)
		if b.win == "input" then
			draw_input(frame, c, b)
		elseif b.win == "list" then
			if c.help then draw_help(frame, c, b) else draw_list(frame, c, b) end
		elseif b.win == "preview" then
			draw_preview(frame, c, b, vars)
		elseif b.win == "status" then
			draw_status(frame, c, b, vars)
		end
	end
	background = nil
	if c.t_key then
		dlog(("lat draw key_to_draw_ms=%.2f"):format((now() - c.t_key) * 1000))
		c.t_key = nil
	end
	want_preview(self)
end

-- chosen_items returns the items that an action applies to, and their root.
-- These are the selected items, or the item under the cursor if none is
-- selected. It returns nil and an error if the server fails.
local function chosen_items(c, action)
	if not c.local_items then
		local res, err = call(c, "picker.chosen", { id = c.id, pos = c.cursor, all = action == "qflist" })
		if not res then return nil, tostring(err) end
		return res.items or {}, res.root
	end
	local items = {}
	for i, it in ipairs(c.local_items) do
		if c.local_sel[i] then items[#items + 1] = it end
	end
	local at = c.local_res and c.local_res[c.cursor + 1]
	if #items == 0 and at then items[1] = c.local_items[at[1]] end
	return items, c.o.spec.root
end

-- The actions that open items. Only these use the target.
local open_actions = { confirm = true, open = true, open_split = true, open_vsplit = true, open_tab = true, qflist = true }

-- openable returns true if an editor can open all of the items.
local function openable(items)
	for _, it in ipairs(items) do
		if not it.path or it.kind == "item" then return false end
	end
	return true
end

-- The fields of the state that describe the list. The chooser replaces them
-- while it is open.
local list_state = {
	"cursor", "top", "pv_top", "rows", "rows_off", "matched", "total", "loading", "partial", "note", "st", "title",
	"local_items", "local_texts", "local_sel", "local_res", "hide_preview",
}

-- The actions that work in the chooser. It ignores the others.
local chooser_actions = {
	confirm = true, open = true, open_split = true, open_vsplit = true, open_tab = true, cancel = true, help = true,
	list_down = true, list_up = true, list_scroll_down = true, list_scroll_up = true, list_top = true, list_bottom = true,
}

-- open_chooser lists the running editors in place of the items. Enter sends the
-- items to an editor, and Esc goes back to the items. The state of the items'
-- list is kept in c.back, so that the picker can show it again if the editor
-- doesn't take the items.
local function open_chooser(self, action, items, root)
	local c = C(self)
	local back = { action = action, items = items, root = root, query = c.field.text }
	for _, k in ipairs(list_state) do back[k] = c[k] end
	c.back = back
	c.local_items, c.local_texts, c.local_sel = {}, {}, {}
	local home = os.getenv("HOME") .. "/"
	local function tilde(p)
		if (p .. "/"):sub(1, #home) == home then return "~" .. p:sub(#home) end
		return p
	end
	for i, e in ipairs(c.targets.running) do
		local file = e.file or ""
		if file:sub(1, #e.cwd + 1) == e.cwd .. "/" then file = file:sub(#e.cwd + 2) end
		c.local_items[i] = { text = e.name .. "  " .. tilde(e.cwd), detail = tilde(file), editor = e }
		c.local_texts[i] = c.local_items[i].text
	end
	c.title, c.st, c.note, c.hide_preview = "Open in", nil, nil, true
	c.cursor, c.top, c.pv_top = 0, 0, 0
	c.field.text = ""
	-- The list is wider without the preview. Rows are cut to its width, so
	-- place it first.
	place_boxes(c, c.w, c.h)
	local_query(c)
end

-- close_chooser goes back to the list of items.
local function close_chooser(self)
	local c = C(self)
	local back = c.back
	for _, k in ipairs(list_state) do c[k] = back[k] end
	c.field.text, c.back = back.query, nil
	place_boxes(c, c.w, c.h)
	query(self)
end

-- deliver passes items to the config, and closes the picker unless the config
-- asks to keep it open. target is nil for the app under the picker, { new =
-- true } for a new editor, or an editor from c.targets.running.
local function deliver(self, action, items, root, target)
	local c = C(self)
	local result, err = rex.invoke("rexide_picker_deliver", {
		action = action, items = items, root = root, origin = c.o.origin, target = target,
		adapter = c.o.adapter, source = c.o.source, query = c.field.text, token = c.o.token, print = c.o.print,
	})
	if target and not result then result = { notice = tostring(err), keep = true } end
	result = result or {}
	if result.keep then
		c.notice = result.notice
		return
	end
	if result.tab then
		editor_tabs[result.tab] = { session = c.o.origin.session, origin = c.o.origin.block, client = c.o.origin.client, active = true }
	end
	c.closed = true
	if c.id then
		call(c, "picker.close", { id = c.id, query = c.field.text, cursor = c.cursor,
			result = { items = items, action = action, root = root } })
	end
	local h = history[c.o.source or ""] or {}
	if c.field.text ~= "" and h[#h] ~= c.field.text then h[#h + 1] = c.field.text end
	history[c.o.source or ""] = h
	pcall(self.emit, self, "chosen", { action = action, items = rex.json.encode(items) })
	if result.notice then
		c.notice = result.notice
		self:redraw()
		self:after(0.8, function() self:close() end)
		return
	end
	self:close()
end

-- finish runs an action on the chosen items. In the chooser, it sends the items
-- to the editor under the cursor.
local function finish(self, action)
	local c = C(self)
	if c.back then
		local at = c.local_res and c.local_res[c.cursor + 1]
		if not at then return end
		local editor, back = c.local_items[at[1]].editor, c.back
		close_chooser(self)
		-- Enter repeats the action that opened the chooser. A split or tab key
		-- replaces it.
		deliver(self, action == "confirm" and back.action or action, back.items, back.root, editor)
		return
	end
	local items, root = chosen_items(c, action)
	if not items then
		c.notice = root
		return
	end
	if #items == 0 then return end
	local target
	if open_actions[action] and c.target then
		if not openable(items) then
			c.notice = "only files open in an editor"
			return
		end
		target = { new = true }
	end
	if target and c.target == "running" then
		if #c.targets.running > 1 then return open_chooser(self, action, items, root) end
		target = c.targets.running[1]
	end
	deliver(self, action, items, root, target)
end

local function cancel(self)
	local c = C(self)
	if c.back then return close_chooser(self) end
	c.closed = true
	if c.id then call(c, "picker.close", { id = c.id, query = c.field.text, cursor = c.cursor }) end
	local h = history[c.o.source or ""] or {}
	if c.field.text ~= "" and h[#h] ~= c.field.text then h[#h + 1] = c.field.text end
	history[c.o.source or ""] = h
	pcall(self.emit, self, "cancelled", { reason = "cancel" })
	self:close()
end

local function move(self, d)
	local c = C(self)
	if c.matched == 0 then return end
	c.cursor = (c.cursor + d) % c.matched
	c.pv_top = 0
end

local function set_query(self, q)
	local c = C(self)
	c.field.text = q
	c.cursor, c.top, c.pv_top = 0, 0, 0
	query(self, KEY_WAIT)
end

-- layer_of returns the ID of the layer that holds this block, if it is
-- floating.
local function layer_of(self)
	local c = C(self)
	if c.layer_id then return c.layer_id end
	local view = rex.call("session.view", { session_id = c.o.session_id })
	for _, w in ipairs(view and view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do
				if b.block_id == self.id then c.layer_id = l.layer_id end
			end
		end
	end
	return c.layer_id
end

-- notify shows a short message in the corner of the input.
local function notify(self, text)
	local c = C(self)
	c.notice = text
	self:after(1.5, function() if c.notice == text then c.notice = nil self:redraw() end end)
end

-- cycle_target changes where a pick opens: the app under the picker, a new
-- editor, then a running editor if there is one. It asks for the editors each
-- time, because one may have started or closed since.
local function cycle_target(self)
	local c = C(self)
	if c.o.print or c.o.token then notify(self, "rexide pick only prints the choice") return end
	-- A source of kind item doesn't say what its items are, so look at them.
	if c.o.kind == "item" and not openable(chosen_items(c, "confirm") or {}) then
		notify(self, "only files open in an editor")
		return
	end
	local res, err = rex.invoke("rexide_picker_targets", { origin = c.o.origin })
	if not res then notify(self, tostring(err)) return end
	c.targets = res
	if not c.target then c.target = "new"
	elseif c.target == "new" and #res.running > 0 then c.target = "running"
	else c.target = nil end
end

-- cycle_layout switches to the next preset in the config's layouts. A float
-- changes to another float in place. If either layout is a split, the picker
-- opens again with the same query.
local function cycle_layout(self)
	local c = C(self)
	local names = c.o.layouts or {}
	if #names == 0 then return end
	local i = 0
	for k, n in ipairs(names) do if n == c.layout_name then i = k end end
	local name = names[i % #names + 1]
	local args = {
		layout = name, source = c.o.source, session_id = c.o.session_id,
		block = c.o.origin and c.o.origin.block, client = c.o.origin and c.o.origin.client, split = c.o.split or not c.o.bounds,
	}
	local res = rex.invoke("rexide_picker_relayout", args)
	if not res then notify(self, "can't switch layout") return end
	if res.reopen then
		-- Opening the picker again would end a "rexide pick" that is waiting
		-- for it.
		if c.o.token then notify(self, name .. " opens a split: not from rexide pick") return end
		c.closed = true
		if c.id then call(c, "picker.close", { id = c.id, query = c.field.text, cursor = c.cursor }) end
		args.open, args.print = true, c.o.print
		rex.invoke("rexide_picker_relayout", args)
		self:close()
		return
	end
	if not layer_of(self) then notify(self, "can't switch layout") return end
	c.l, c.layout_name, c.o.bounds, c.maximized = res.layout, res.layout_name, res.bounds, false
	c.hide_preview = nil
	for _, w in ipairs(c.l.hidden or {}) do if w == "preview" then c.hide_preview = true end end
	c.boxes_key = nil
	rex.call("session.resize_layer", { session_id = c.o.session_id, layer_id = c.layer_id, bounds = res.bounds })
	notify(self, "layout: " .. name)
end

local function toggle(self, name)
	local c = C(self)
	if name == "preview" then
		c.hide_preview = not c.hide_preview
		c.boxes_key = nil
		return
	end
	if name == "maximize" then
		if not c.o.bounds or not layer_of(self) then return end
		c.maximized = not c.maximized
		local b = c.maximized and { 0, 0, 1, 1 } or c.o.bounds
		rex.call("session.resize_layer", { session_id = c.o.session_id, layer_id = c.layer_id, bounds = b })
		return
	end
	if c.local_items then return end
	local st, err = call(c, "picker.toggle", { id = c.id, name = name })
	if not st then
		c.notice = tostring(err):gsub("^bad_params: ", "")
		self:after(1.5, function() c.notice = nil self:redraw() end)
		return
	end
	local was_live = c.st and c.st.live
	c.st = st
	if name == "live" then
		-- When live mode turns off, the pattern stays and the input filters
		-- its matches. When it turns on, the pattern goes back into the input.
		if was_live and not st.live then set_query(self, "") return end
		if not was_live and st.live then set_query(self, st.search or "") return end
	end
	c.cursor, c.top = 0, 0
	query(self, KEY_WAIT)
end

local function select_at(self, how)
	local c = C(self)
	if c.local_items then
		if how == "all" then
			local all = true
			for _, r in ipairs(c.local_res or {}) do all = all and c.local_sel[r[1]] end
			for _, r in ipairs(c.local_res or {}) do c.local_sel[r[1]] = not all or nil end
		elseif c.local_res and c.local_res[c.cursor + 1] then
			local i = c.local_res[c.cursor + 1][1]
			c.local_sel[i] = not c.local_sel[i] or nil
		end
		local_query(c)
		return
	end
	local st = call(c, "picker.select", { id = c.id, how = how, pos = c.cursor })
	if st then c.st = st end
	query(self)
end

local actions = {
	confirm = function(self) finish(self, "confirm") end,
	cancel = cancel,
	list_down = function(self) move(self, 1) end,
	list_up = function(self) move(self, -1) end,
	list_scroll_down = function(self)
		local c = C(self)
		c.cursor = math.min(c.cursor + list_rows(c), math.max(0, c.matched - 1))
		c.pv_top = 0
	end,
	list_scroll_up = function(self)
		local c = C(self)
		c.cursor = math.max(c.cursor - list_rows(c), 0)
		c.pv_top = 0
	end,
	list_top = function(self) C(self).cursor = 0 end,
	list_bottom = function(self) local c = C(self) c.cursor = math.max(0, c.matched - 1) end,
	preview_scroll_down = function(self)
		local c = C(self)
		local b = layout.find(c.boxes or {}, "preview")
		local pv = c.pv
		if not b or not pv then return end
		local top = (c.pv_top > 0 and c.pv_top or pv.first or 1) + math.max(1, math.floor(b.h / 2))
		c.pv_top = math.min(top, math.max(1, (pv.total or 0) - b.h + 1))
	end,
	preview_scroll_up = function(self)
		local c = C(self)
		local b = layout.find(c.boxes or {}, "preview")
		local pv = c.pv
		if not b or not pv then return end
		c.pv_top = math.max(1, (c.pv_top > 0 and c.pv_top or pv.first or 1) - math.max(1, math.floor(b.h / 2)))
	end,
	select_and_next = function(self) select_at(self, "toggle") move(self, 1) end,
	select_and_prev = function(self) select_at(self, "toggle") move(self, -1) end,
	select_all = function(self) select_at(self, "all") end,
	toggle_live = function(self) toggle(self, "live") end,
	toggle_hidden = function(self) toggle(self, "hidden") end,
	toggle_ignored = function(self) toggle(self, "ignored") end,
	toggle_follow = function(self) toggle(self, "follow") end,
	toggle_regex = function(self) toggle(self, "regex") end,
	toggle_preview = function(self) toggle(self, "preview") end,
	toggle_maximize = function(self) toggle(self, "maximize") end,
	cycle_layout = cycle_layout,
	cycle_target = cycle_target,
	history_back = function(self)
		local c = C(self)
		local h = history[c.o.source or ""] or {}
		if #h == 0 then return end
		c.hist = math.max(1, (c.hist or (#h + 1)) - 1)
		set_query(self, h[c.hist])
	end,
	history_forward = function(self)
		local c = C(self)
		local h = history[c.o.source or ""] or {}
		if not c.hist then return end
		c.hist = c.hist + 1
		if c.hist > #h then c.hist = nil set_query(self, "") return end
		set_query(self, h[c.hist])
	end,
	help = function(self) local c = C(self) c.help = not c.help end,
}

local function key(self, ev)
	local c = C(self)
	if c.failed then
		if ev.key == "esc" or ev.key == "ctrl+c" or ev.key == "enter" then self:close() end
		return
	end
	if c.closed then return end
	c.t_key = now()
	if c.help then
		c.help = false
		self:redraw()
		return
	end
	local name = c.keys[ev.key]
	-- "?" opens the help only if the input is empty. Otherwise it is typed as
	-- text.
	if ev.key == "?" and c.field.text ~= "" then name = nil end
	c.notice = nil
	if name and c.back and not chooser_actions[name] then
		self:redraw()
		return
	end
	if name then
		local fn = actions[name]
		if fn then
			fn(self)
		else
			-- Every other action ends the picker, such as open, qflist or one
			-- of the user's own.
			finish(self, name)
		end
		if not c.closed then
			settle(self)
			self:redraw()
		end
		return
	end
	local before = c.field.text
	c.field:key(ev)
	if c.field.text ~= before then
		c.cursor, c.top, c.pv_top, c.hist = 0, 0, 0, nil
		query(self, KEY_WAIT)
	end
	settle(self)
	self:redraw()
end

local function create(self, opts)
	local c = C(self)
	check_debug()
	local raw = (opts and opts.config) or (self.options and self.options.config) or ""
	local o = decode(raw) or {}
	o.bin = o.bin or "rexide"
	c.o = o
	c.theme = setmetatable(o.theme or {}, { __index = theme_default })
	for k, v in pairs(theme_default) do
		if c.theme[k] == nil then c.theme[k] = v end
	end
	c.l = o.layout or layout.resolve(nil, { cols = 120 })
	c.layout_name = o.layout_name
	c.keys = o.keys or keymod.build({})
	c.title = o.title or "Pick"
	c.prompt = o.prompt
	c.field = rex.tui.field()
	c.cursor, c.top, c.pv_top = 0, 0, 0
	c.rows, c.rows_off = {}, 0
	c.matched, c.total = 0, 0
	for _, w in ipairs(c.l.hidden or {}) do
		if w == "preview" then c.hide_preview = true end
	end
	local spec = o.spec or {}
	-- Filter a short list of items here if there is nothing to preview.
	if spec.source == "items" and spec.items and #spec.items <= (o.local_max or 300) and not o.token and not o.resume then
		c.local_items, c.local_texts, c.local_sel = spec.items, {}, {}
		for i, it in ipairs(spec.items) do c.local_texts[i] = it.text or it.label or "" end
		c.hide_preview = c.hide_preview or not spec.preview
		if o.query then c.field.text = o.query end
		local_query(c)
		return
	end
	local t0 = now()
	local res, err = call(c, "picker.open", { spec = spec, origin = o.origin, resume = o.resume, token = o.token })
	if not res then
		c.failed = tostring(err)
		log("open failed:", c.failed)
		return
	end
	c.id = res.id
	c.st = res.state
	-- Use the title from the server, which may come from "rexide pick
	-- --title".
	if res.title and res.title ~= "" then c.title = res.title end
	local q = res.query
	if (q == nil or q == "") and o.query then q = o.query end
	if q and q ~= "" then c.field.text = q end
	if res.cursor then c.cursor = res.cursor end
	if res.note and res.note ~= "" then c.note = res.note end
	-- If an app is registered for the block and takes this kind of item, say
	-- so in the footer.
	local r = res.receiver
	if o.receiver_hint and type(r) == "table" then
		local takes = type(r.kinds) ~= "table" or #r.kinds == 0
		for _, k in ipairs(type(r.kinds) == "table" and r.kinds or {}) do
			if k == o.kind then takes = true end
		end
		if takes then c.o.hint = "⏎ open → " .. tostring(r.name or r.kind) end
	end
	dlog(("lat open roundtrip_ms=%.2f"):format((now() - t0) * 1000))
	query(self, KEY_WAIT)
end

rex.block_type({
	name = "dev.rexide.picker",
	title = "Picker",
	description = "rexide's fuzzy picker: files, grep, buffers and your own lists.",
	options = {
		type = "object",
		properties = {
			config = { type = "string", description = "The picker's resolved config, as JSON (rexide.picker makes it)." },
		},
	},
	events = {
		chosen = { action = "string", items = "string" },
		cancelled = { reason = "string" },
	},
	create = create,
	draw = function(self, frame)
		local ok, err = xpcall(function() draw(self, frame) end, debug.traceback)
		if not ok then log("draw:", err) end
	end,
	key = key,
	close = function(self)
		local c = C(self)
		if not c.closed and c.id then
			c.closed = true
			call(c, "picker.close", { id = c.id, query = c.field.text, cursor = c.cursor })
		end
	end,
})
