-- The picker block, dev.rexide.picker.
--
-- The block shows the input and a list of items. It sends the query to the
-- rexide server and draws the rows that come back. It filters a short list of
-- items itself. The preview is a separate block in a pane next to this one. See
-- preview.lua.
--
-- The config module (rexide.picker) opens the block with one option, config.
-- It is a JSON object that holds the resolved spec, layout, keys, origin and
-- adapter hint.
--
-- When the user chooses items, the block passes them to the action
-- rexide_picker_deliver. That action sends them to the app registered for the
-- block, or to an adapter if there is none.
--
-- The action cycle_target changes where the items go: to the app under the picker,
-- or to an editor or a coding agent. If several editors or agents are running, the
-- block lists them in place of the items. See open_chooser.

local layout = require("rexide.picker.layout")
local keymod = require("rexide.picker.keys")
local focus = require("rexide.picker.focus")
local fuzzy = require("rexide.picker.fuzzy")
local paint = require("rexide.picker.paint")
-- This also defines the preview block.
local preview = require("rexide.picker.preview")
local server = require("rexide.picker.server")

local now = rex.time.monotonic
local unpack = table.unpack or unpack
local width = rex.text.width
local call, log, debug_log = server.call, server.log, server.debug_log
local style, trunc = paint.style, paint.trunc

-- The queries typed for each source, newest last.
local history = {}

-- The tabs that were opened for a new editor or agent, by window ID. Each entry is
-- { session, origin, client, active }: origin is the block that the pick was
-- made over, client is the app that made it, and active is whether the user is
-- in the tab.
local editor_tabs = {}

-- The open pickers, by block ID.
local pickers = {}

local check_panes

-- When a pane opens, closes or moves, check the panes of each picker in that
-- session.
rex.on("session_view_changed", function(ctx, ev)
	local session = ev.session_id or ctx.session_id
	for _, self in pairs(pickers) do
		local c = self.cache
		-- These events often come in groups, so wait a moment and check once.
		if c.o.session_id == session and not c.checking then
			c.checking = true
			self:after(0.02, function() c.checking = false check_panes(self) end)
		end
	end
end)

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

local function decode(s)
	local ok, v = pcall(rex.json.decode, s)
	if ok then return v end
end

-- C returns the picker's state. It is kept in self.cache, because Rex saves
-- self.state as JSON.
local function C(self) return self.cache end

-- list_rows returns the number of rows that the list can show.
local function list_rows(c)
	return c.boxes and math.max(c.boxes.list.h, 1) or 20
end

-- list_width returns the width available for the text of a row. The first three
-- cells are for the mark of a selected item and the space around it.
local function list_width(c)
	return c.boxes and math.max(c.boxes.list.w - 3, 10) or 78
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
	local p, err = call("picker.query", {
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
	debug_log(("lat query=%q matched=%d total=%d loading=%s partial=%s server_us=%d roundtrip_ms=%.2f"):format(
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

-- preview_request returns the request for the item under the cursor, or nil if
-- there is none. See preview.lua.
local function preview_request(c)
	if c.matched == 0 then return nil end
	if c.local_items then
		local it = c.local_items[c.local_res[c.cursor + 1][1]]
		if it.path then return preview.request({ path = it.path, line = it.line, directory = c.o.spec.root }) end
		return preview.request({ text = it.preview or it.text, title = it.text })
	end
	-- The key includes the text of the row, because another item can move to the
	-- same position when the results change.
	local r = c.rows[c.cursor - c.rows_off + 1]
	local key = { c.cursor }
	for _, sp in ipairs(r and r.s or {}) do key[#key + 1] = sp.t end
	return { method = "picker.preview", params = { id = c.id, pos = c.cursor }, key = table.concat(key, "|") }
end

-- update_preview shows the item under the cursor in the preview, if it is open.
-- It doesn't let Rex draw in between, so the picker and the preview change
-- together. While the user chooses an editor or an agent, the preview stays on
-- the file that will go there.
local function update_preview(c)
	if not c.pane or c.closed or c.back then return end
	local request = preview_request(c)
	c.shown = request and request.key
	preview.show(c.pane, request, c.t_key)
end

-- want_preview updates the preview after a draw, if the item under the cursor
-- has changed. This happens when new rows arrive while the user isn't typing.
local function want_preview(self)
	local c = C(self)
	if not c.pane or c.back or c.pv_scheduled then return end
	local request = preview_request(c)
	if c.shown == (request and request.key) then return end
	c.pv_scheduled = true
	self:after(0, function()
		c.pv_scheduled = false
		update_preview(c)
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
	update_preview(c)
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

-- hint_text returns the footer text that says what Enter does.
local function hint_text(c)
	if c.back then return c.target == "running_agents" and "⏎ send → this agent" or "⏎ open → this editor" end
	if c.target == "new_editor" then
		if not c.targets.new_editor then return c.targets.no_editor end
		return "⏎ open → new " .. c.targets.new_editor.name
	end
	if c.target == "running_editors" then
		local list = c.targets.running_editors
		if #list == 1 then return "⏎ open → " .. list[1].title end
		return "⏎ open → running editor (" .. #list .. ")…"
	end
	if c.target == "running_agents" then
		local list = c.targets.running_agents
		if #list == 1 then return "⏎ " .. list[1].hint end
		return "⏎ send → running agent (" .. #list .. ")…"
	end
	if c.target == "new_agent" then return "⏎ " .. c.targets.new_agent.hint end
	return c.o.hint or ""
end

-- count_text returns the number of matches and the number of items, as in
-- "3/120". It starts with "…" while the list is loading.
local function count_text(c)
	return (c.loading and "… " or "") .. c.matched .. "/" .. c.total
end

-- draw_status draws the status line. A notice, or else the hint, is on the
-- left. The keys, the active modes and the count are on the right. If there
-- isn't enough room, it leaves out the keys, and then cuts the text on the
-- left.
local function draw_status(frame, c, b)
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
	local modes = flags_text(c)
	if c.st and c.st.live and c.st.can_live then modes = "live" .. (modes ~= "" and " " or "") .. modes end
	local count = (modes ~= "" and modes .. "  " or "") .. count_text(c)
	local right = table.concat(keys, "  ") .. (#keys > 0 and "   " or "") .. count
	local hint = c.notice or hint_text(c)
	if width(hint) + 2 + width(right) > b.w then right = count end
	hint = trunc(hint, b.w - width(right) - 2)
	frame:print(b.x, b.y, style(c.theme, c.notice and "notice" or "hint")(hint))
	frame:print(b.x + math.max(0, b.w - width(right)), b.y, style(c.theme, "counter")(right))
end

local function draw_input(frame, c, b)
	local prompt = c.prompt or "❯ "
	local pw = width(prompt)
	frame:print(b.x, b.y, style(c.theme, "prompt")(prompt))
	local fw = math.max(1, b.w - pw)
	region(frame, b.x + pw, b.y, fw, 1):field(c.field)
	if c.field.text == "" then
		-- Leave the first cell for the cursor.
		frame:print(b.x + pw + 1, b.y, style(c.theme, "dim")(trunc(c.title, fw - 1)))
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
	-- With the input below the list, the first item is at the bottom.
	local upward = c.l.input == "bottom"
	if c.matched == 0 then
		local msg = c.note or (c.loading and "Loading…" or (c.id or c.local_items) and "No results" or "Starting…")
		msg = trunc(msg, b.w - 2)
		frame:print(b.x + math.floor((b.w - width(msg)) / 2), b.y + math.floor((h - 1) / 2), style(c.theme, "dim")(msg))
		return
	end
	for i = 0, h - 1 do
		local pos = c.top + i
		if pos >= c.matched then break end
		local y = upward and (b.y + h - 1 - i) or (b.y + i)
		local r = c.rows[pos - c.rows_off + 1]
		local cur = pos == c.cursor
		local sel = cur and "selected" or nil
		local blank = style(c.theme, "", nil, nil, sel)(" ")
		local mark = (r and r.sel) and style(c.theme, "marked", nil, nil, sel)("●") or blank
		local parts = { blank, mark, blank }
		local used = 3
		if r then
			for _, sp in ipairs(r.s or {}) do
				-- Dim text is hard to read on the highlight of the current
				-- row, so use the normal colour there.
				if cur and (sp.s == "dir" or sp.s == "dim") then
					sp = { t = sp.t, s = "", fg = sp.fg, b = sp.b }
				end
				parts[#parts + 1] = paint.span(c.theme, sp, sel)
				used = used + width(sp.t)
			end
		end
		if cur and used < b.w then parts[#parts + 1] = style(c.theme, "", nil, nil, sel)(string.rep(" ", b.w - used)) end
		frame:print(b.x, y, unpack(parts))
	end
end

-- place_boxes sets the position of the input, the list and the status line in a
-- block of w by h cells. It returns true if the size has changed.
--
-- The status line is always in the last row. There is a blank row between the
-- parts.
local function place_boxes(c, w, h)
	if c.w == w and c.h == h then return false end
	c.w, c.h = w, h
	local bottom = c.l.input == "bottom"
	c.boxes = {
		input = { x = 2, y = bottom and h - 2 or 1, w = w - 2 },
		list = { x = 1, y = bottom and 1 or 3, w = w, h = h - 4 },
		status = { x = 2, y = h, w = w - 2 },
	}
	return true
end

local function draw(self, frame)
	local c = C(self)
	if c.failed then
		frame:print(1, 1, style(c.theme, "deleted")("rexide: " .. c.failed))
		frame:print(1, 2, style(c.theme, "dim")("esc closes · rexide doctor explains the setup"))
		return
	end
	local resized = place_boxes(c, frame.width, frame.height)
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
	local b = c.boxes
	draw_input(frame, c, b.input)
	if c.help then draw_help(frame, c, b.list) else draw_list(frame, c, b.list) end
	draw_status(frame, c, b.status)
	if c.t_key then
		debug_log(("lat draw key_to_draw_ms=%.2f"):format((now() - c.t_key) * 1000))
		c.t_key = nil
	end
	want_preview(self)
end

-- chosen_items returns the items that an action applies to, and their root.
-- These are the selected items, or the item under the cursor if none is
-- selected. It returns nil and an error if the server fails.
local function chosen_items(c, action)
	if not c.local_items then
		local res, err = call("picker.chosen", { id = c.id, pos = c.cursor, all = action == "qflist" })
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

local only_files_notice = "only files can go to an editor or agent"

-- The actions that open items. Only these use the target.
local open_actions = { confirm = true, open = true, open_split = true, open_vsplit = true, open_tab = true, qflist = true }

-- openable returns true if all of the items are files. Only files can go to a
-- target.
local function openable(items)
	for _, it in ipairs(items) do
		if not it.path or it.kind == "item" then return false end
	end
	return true
end

-- The fields of the state that describe the list. The chooser replaces them
-- while it is open.
local list_state = {
	"cursor", "top", "rows", "rows_off", "matched", "total", "loading", "partial", "note", "st", "title",
	"local_items", "local_texts", "local_sel", "local_res",
}

-- The actions that work in the chooser. It ignores the others.
local chooser_actions = {
	confirm = true, open = true, open_split = true, open_vsplit = true, open_tab = true, cancel = true, help = true,
	list_down = true, list_up = true, list_scroll_down = true, list_scroll_up = true, list_first = true, list_last = true,
}

-- open_chooser lists the running editors or agents in place of the items. Enter
-- sends the items to one, and Esc goes back to the items. The state of the
-- items' list is kept in c.back, so that the picker can show it again if the
-- editor or agent doesn't take the items.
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
	for i, e in ipairs(c.targets[c.target]) do
		-- The detail is the file that an editor shows, or the title of an agent's
		-- terminal.
		local detail = e.detail or ""
		if detail:sub(1, #e.cwd + 1) == e.cwd .. "/" then detail = detail:sub(#e.cwd + 2) end
		c.local_items[i] = { text = e.name .. "  " .. tilde(e.cwd), detail = tilde(detail), target = e }
		c.local_texts[i] = c.local_items[i].text
	end
	c.title, c.st, c.note = c.target == "running_agents" and "Send to" or "Open in", nil, nil
	c.cursor, c.top = 0, 0
	c.field.text = ""
	local_query(c)
end

-- close_chooser goes back to the list of items.
local function close_chooser(self)
	local c = C(self)
	local back = c.back
	for _, k in ipairs(list_state) do c[k] = back[k] end
	c.field.text, c.back = back.query, nil
	query(self)
end

-- find_layers returns the ID of the layer that each block of the session is in,
-- by block ID. It leaves out the blocks that aren't in a window.
local function find_layers(c)
	local out = {}
	local view = rex.call("session.view", { session_id = c.o.session_id })
	for _, w in ipairs(view and view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do out[b.block_id] = l.layer_id end
		end
	end
	return out
end

-- resize_layer gives the picker's layer the size from its layout, or that of
-- the window if the picker is maximized.
local function resize_layer(self)
	local c = C(self)
	rex.call("session.resize_layer", { session_id = c.o.session_id, layer_id = find_layers(c)[self.id],
		bounds = c.maximized and { 0, 0, 1, 1 } or c.o.bounds })
end

-- close_picker closes the picker and its preview. It closes their layer, so
-- that both go at once. If they closed one after the other, the second one
-- would fill the layer for a moment.
local function close_picker(self)
	local c = C(self)
	local layer = c.pane and find_layers(c)[self.id]
	if not layer or not rex.call("session.close_layer", { session_id = c.o.session_id, layer_id = layer }) then self:close() end
end

-- close_preview closes the preview, and leaves the picker open.
local function close_preview(c)
	local pane = c.pane
	c.pane = nil
	preview.detach(c.o.pair)
	pane:close()
end

local key

-- attach_preview connects the picker to its preview, or to the one that opens
-- next. pane is only needed to connect a preview again after detach.
local function attach_preview(self, pane)
	local c = C(self)
	preview.attach(c.o.pair, {
		on_attach = function(p)
			c.pane = p
			update_preview(c)
		end,
		-- If the user closes the preview, the picker stays open. The action
		-- toggle_preview can then open the preview again.
		on_close = function()
			c.pane = nil
			if not c.closed then self:redraw() end
		end,
		-- Move the focus to the picker, and act on the key there. Esc only moves
		-- the focus. The keys that scroll the preview from the picker keep the
		-- focus where it is.
		on_key = function(ev)
			if ev.key ~= "esc" then key(self, ev) end
			local name = c.keys[ev.key] or ""
			if c.closed or name:match("^preview_scroll") then return end
			rex.call("session.focus_block", { session_id = c.o.session_id, block_id = self.id })
		end,
	}, pane)
end

-- open_preview opens the preview next to the picker.
local function open_preview(self)
	local c = C(self)
	attach_preview(self)
	local split = layout.split(c.l)
	local res, err = rex.call("session.new_split", {
		session_id = c.o.session_id, anchor_id = self.id, focus = false,
		direction = split.direction, side = split.side, ratio = split.ratio, layout = layout.preview_block(c.o.pair),
	})
	if not res then c.notice = tostring(err) return end
	-- Let the app that shows the session set the size of the block.
	rex.call("session.disown_block", { session_id = c.o.session_id, block_ids = res.block_ids })
end

-- check_panes handles a pane that the user has closed in the Rex app, or
-- brought back with undo. If the picker is gone, its preview closes too. If the
-- preview is gone, the picker stays open.
--
-- When the user closes a pane, Rex only removes its block from the window. The
-- block keeps running, and Rex doesn't call its close function until it is too
-- late to undo. Until then, looking for the block in the window is the only way
-- to tell.
function check_panes(self)
	local c = C(self)
	local layers = find_layers(c)
	if c.closed then return end
	if not layers[self.id] then
		-- If the picker has never been in the window, it is still opening.
		if c.placed and c.pane then
			c.reopen = true
			close_preview(c)
		end
		return
	end
	c.placed = true
	if c.reopen then
		c.reopen = false
		open_preview(self)
	elseif c.pane then
		if layers[c.pane.id] then
			c.pane_placed = c.pane
		elseif c.pane_placed == c.pane then
			c.lost, c.pane = c.pane, nil
			preview.detach(c.o.pair)
			self:redraw()
		end
	elseif c.lost and layers[c.lost.id] then
		attach_preview(self, c.lost)
		c.lost = nil
		self:redraw()
	end
end

-- deliver passes items to the config, and closes the picker unless the config
-- asks to keep it open. target is one of these:
--
--   nil                    the app under the picker
--   { new_editor = true }  a new editor
--   { new_agent = true }   a new agent
--   a list entry           a running editor or agent, from c.targets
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
		call("picker.close", { id = c.id, query = c.field.text, cursor = c.cursor,
			result = { items = items, action = action, root = root } })
	end
	local h = history[c.o.source or ""] or {}
	if c.field.text ~= "" and h[#h] ~= c.field.text then h[#h + 1] = c.field.text end
	history[c.o.source or ""] = h
	pcall(self.emit, self, "chosen", { action = action, items = rex.json.encode(items) })
	if result.notice then
		c.notice = result.notice
		self:redraw()
		self:after(0.8, function() close_picker(self) end)
		return
	end
	close_picker(self)
end

-- finish runs an action on the chosen items. In the chooser, it sends the items
-- to the editor or agent under the cursor.
local function finish(self, action)
	local c = C(self)
	if c.back then
		local at = c.local_res and c.local_res[c.cursor + 1]
		if not at then return end
		local target, back = c.local_items[at[1]].target, c.back
		close_chooser(self)
		-- Enter repeats the action that opened the chooser. A split or tab key
		-- replaces it.
		deliver(self, action == "confirm" and back.action or action, back.items, back.root, target)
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
			c.notice = only_files_notice
			return
		end
		target = { [c.target] = true }
	end
	if target and (c.target == "running_editors" or c.target == "running_agents") then
		local list = c.targets[c.target]
		if #list > 1 then return open_chooser(self, action, items, root) end
		target = list[1]
	end
	deliver(self, action, items, root, target)
end

local function cancel(self)
	local c = C(self)
	if c.back then return close_chooser(self) end
	c.closed = true
	if c.id then call("picker.close", { id = c.id, query = c.field.text, cursor = c.cursor }) end
	local h = history[c.o.source or ""] or {}
	if c.field.text ~= "" and h[#h] ~= c.field.text then h[#h + 1] = c.field.text end
	history[c.o.source or ""] = h
	pcall(self.emit, self, "cancelled", { reason = "cancel" })
	close_picker(self)
end

-- move moves the cursor by d items, and wraps around at the ends of the list.
local function move(self, d)
	local c = C(self)
	if c.matched == 0 then return end
	c.cursor = (c.cursor + d) % c.matched
end

-- from_screen converts a distance down the screen to a distance in the list.
-- The two differ if the input is at the bottom, because the list then goes
-- upward.
local function from_screen(self, d)
	return C(self).l.input == "bottom" and -d or d
end

-- page moves the cursor by d pages, and stops at the ends of the list.
local function page(self, d)
	local c = C(self)
	c.cursor = math.max(0, math.min(c.cursor + d * list_rows(c), c.matched - 1))
end

local function set_query(self, q)
	local c = C(self)
	c.field.text = q
	c.cursor, c.top = 0, 0
	query(self, KEY_WAIT)
end

-- notify shows a message in the status line for a moment.
local function notify(self, text)
	local c = C(self)
	c.notice = text
	self:after(1.5, function() if c.notice == text then c.notice = nil self:redraw() end end)
end

-- cycle_target moves to the next place where a pick can go. The order is the app
-- under the picker, a new editor, a running editor, a running agent and a new
-- agent. It skips the ones that aren't available. It asks for them each time,
-- because an editor or agent may have started or closed since.
local function cycle_target(self)
	local c = C(self)
	if c.o.print or c.o.token then notify(self, "rexide pick only prints the choice") return end
	-- A source of kind item doesn't say what its items are, so look at them.
	if c.o.kind == "item" and not openable(chosen_items(c, "confirm") or {}) then
		notify(self, only_files_notice)
		return
	end
	-- The items are files, even if the kind of the source is only item.
	local kind = c.o.kind ~= "item" and c.o.kind or "file"
	local res, err = rex.invoke("rexide_picker_targets", { origin = c.o.origin, kind = kind })
	if not res then notify(self, tostring(err)) return end
	-- When rexide is updated, Rex loads this file again by itself, but it loads the
	-- config module only on a reload. An older config module lists no agents.
	if not res.running_agents then notify(self, "rexide has changed: run rex config reload") return end
	c.targets = res
	-- A new editor is always offered. If none is set, the footer says how to set it.
	local offered = {
		new_editor = true, running_editors = #res.running_editors > 0,
		running_agents = #res.running_agents > 0, new_agent = res.new_agent,
	}
	local passed = not c.target
	for _, target in ipairs({ "new_editor", "running_editors", "running_agents", "new_agent" }) do
		if passed and offered[target] then c.target = target return end
		passed = passed or target == c.target
	end
	c.target = nil
end

-- cycle_preview moves the preview to the next side of the picker. If the
-- preview is hidden, it opens there.
local function cycle_preview(self)
	local c = C(self)
	c.l.side = layout.next_side[c.l.side]
	c.o.bounds = layout.bounds(c.l, c.o.cols, c.o.rows)
	notify(self, "preview: " .. c.l.side)
	if c.pane then
		local split = layout.split(c.l)
		local ok, err = rex.call("session.move_block", {
			session_id = c.o.session_id, block_id = c.pane.id, anchor_block_id = self.id,
			direction = split.direction, side = split.side, ratio = split.ratio,
		})
		if not ok then c.notice = tostring(err) return end
	else
		open_preview(self)
	end
	-- The default size depends on the side.
	resize_layer(self)
end

local function toggle(self, name)
	local c = C(self)
	if name == "preview" then
		if c.pane then close_preview(c) else open_preview(self) end
		return
	end
	if name == "maximize" then
		c.maximized = not c.maximized
		resize_layer(self)
		return
	end
	if c.local_items then return end
	local st, err = call("picker.toggle", { id = c.id, name = name })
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
	local st = call("picker.select", { id = c.id, how = how, pos = c.cursor })
	if st then c.st = st end
	query(self)
end

local actions = {
	confirm = function(self) finish(self, "confirm") end,
	cancel = cancel,
	list_down = function(self) move(self, from_screen(self, 1)) end,
	list_up = function(self) move(self, from_screen(self, -1)) end,
	list_scroll_down = function(self) page(self, from_screen(self, 1)) end,
	list_scroll_up = function(self) page(self, from_screen(self, -1)) end,
	list_first = function(self) C(self).cursor = 0 end,
	list_last = function(self) local c = C(self) c.cursor = math.max(0, c.matched - 1) end,
	preview_scroll_down = function(self)
		local c = C(self)
		if c.pane then preview.scroll(c.pane, "pages", 0.5) end
	end,
	preview_scroll_up = function(self)
		local c = C(self)
		if c.pane then preview.scroll(c.pane, "pages", -0.5) end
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
	cycle_preview = cycle_preview,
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

function key(self, ev)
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
		c.cursor, c.top, c.hist = 0, 0, nil
		query(self, KEY_WAIT)
	end
	settle(self)
	self:redraw()
end

local function create(self, opts)
	local c = C(self)
	server.check_debug()
	local raw = (opts and opts.config) or (self.options and self.options.config) or ""
	local o = decode(raw) or {}
	c.o = o
	c.theme = paint.themed()
	c.l = o.layout
	c.keys = o.keys or keymod.build({})
	c.title = o.title or "Pick"
	c.prompt = o.prompt
	c.field = rex.tui.field()
	c.cursor, c.top = 0, 0
	c.rows, c.rows_off = {}, 0
	c.matched, c.total = 0, 0
	-- preview.set_label uses these fields.
	c.session, c.label_checked, c.pair = o.session_id, true, o.pair
	pickers[self.id] = self
	attach_preview(self)
	-- The picker may miss the event for its own layer, so check once without it.
	self:after(0.2, function() check_panes(self) end)
	local spec = o.spec or {}
	-- Filter a short list of items here if there is nothing to preview.
	if spec.source == "items" and spec.items and #spec.items <= (o.local_max or 300) and not o.token and not o.resume then
		c.local_items, c.local_texts, c.local_sel = spec.items, {}, {}
		for i, it in ipairs(spec.items) do c.local_texts[i] = it.text or it.label or "" end
		if o.query then c.field.text = o.query end
		local_query(c)
		return
	end
	local t0 = now()
	local res, err = call("picker.open", { spec = spec, origin = o.origin, resume = o.resume, token = o.token })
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
	if c.title ~= o.title then preview.set_label(self, c.title) end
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
	debug_log(("lat open roundtrip_ms=%.2f"):format((now() - t0) * 1000))
	query(self, KEY_WAIT)
	update_preview(c)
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
			call("picker.close", { id = c.id, query = c.field.text, cursor = c.cursor })
		end
		c.closed = true
		pickers[self.id] = nil
		if c.pane then close_preview(c) end
	end,
})
