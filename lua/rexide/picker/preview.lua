-- The preview block, dev.rexide.preview. It shows a file, a directory or some
-- text. It is the second pane of a picker, and also works on its own. For how
-- to use it from a script or a plugin, see docs/preview.md.
--
-- A picker and its preview are two blocks in one process. They find each other
-- through the option pair, which is an ID that the picker makes up. The picker
-- then calls the functions in this module directly. If it called the block's
-- show method instead, Rex could draw the picker before the preview has
-- changed.
--
-- The content of a preview is described by a request:
--
--   method  the method of the rexide server that returns the preview
--   params  the parameters of that method, without the size
--   key     a string that identifies the content, so that the preview doesn't fetch
--           the same content twice

local server = require("rexide.picker.server")
local paint = require("rexide.picker.paint")

local M = {}

local now = rex.time.monotonic

-- The preview blocks that belong to a picker, by pair.
local panes = {}

-- The pickers that have a preview, by pair. Each one is the callbacks table
-- that the picker passed to attach.
local pickers = {}

-- attach(pair, callbacks, pane) connects a picker to its preview. The two
-- blocks can start in either order. pane is only needed to connect a preview
-- again after detach. callbacks has these functions:
--
--   on_attach(pane)  the preview is ready
--   on_close()       the preview has closed
--   on_key(event)    the user pressed a key in the preview that doesn't scroll it
function M.attach(pair, callbacks, pane)
	pickers[pair], panes[pair] = callbacks, pane or panes[pair]
	if panes[pair] then callbacks.on_attach(panes[pair]) end
end

-- detach(pair) disconnects a picker from its preview. The picker can then open
-- a new preview, even if the old one hasn't closed yet.
function M.detach(pair)
	pickers[pair], panes[pair] = nil, nil
end

-- find_block returns the session that a block is in, and the label of the
-- block.
local function find_block(id)
	local list = rex.call("session.list") or {}
	for _, s in ipairs(list.sessions or list) do
		local view = rex.call("session.view", { session_id = s.session_id })
		for _, w in ipairs(view and view.windows or {}) do
			for _, l in ipairs(w.layers or {}) do
				for _, b in ipairs(l.blocks or {}) do
					if b.block_id == id then return s.session_id, b.label end
				end
			end
		end
	end
end

-- The shortest time between two changes of a label, in seconds. Rex tells every
-- connected app about each change, so holding down a key must not change the
-- label for every row.
local LABEL_INTERVAL = 0.05

-- set_label(self, text, name) sets the label of a block, which names its pane in
-- the Rex app. It keeps a label that the user has set.
--
-- It also sets the title, which the tab bar shows while the block has the focus.
-- For a picker and its preview, the title is "Pick: " and the name. The name is
-- optional, and is the same as text by default.
--
-- The label changes shortly after this function returns. Changing it at once
-- would let Rex draw before the caller has finished.
function M.set_label(self, text, name)
	local c = self.cache
	self:set_title(c.pair and "Pick: " .. (name or text) or text)
	c.label = text
	if c.label_timer or c.label_set == text then return end
	c.label_timer = true
	self:after(math.max(0.01, LABEL_INTERVAL - (now() - (c.label_at or 0))), function()
		if not c.label_checked then
			local session, label = find_block(self.id)
			c.session, c.label_checked = session, true
			c.label_fixed = not c.pair and label ~= "preview" and label ~= (self.state or {}).label
		end
		c.label_timer, c.label_at = false, now()
		-- Rex accepts up to 128 characters, and no control characters.
		local label = paint.trunc(c.label:gsub("%c", " "), 120)
		c.label_set = c.label
		if c.closed or c.label_fixed or not c.session then return end
		rex.call("session.set_block_label", { session_id = c.session, block_id = self.id, label = label })
		-- Remember the label, to tell it from one that the user sets, even
		-- after a restart.
		if not c.pair then
			local st = {}
			for k, v in pairs(self.state or {}) do st[k] = v end
			st.label = label
			self.state = st
		end
	end)
end

-- label_text returns the label for a preview from the server. It puts the name
-- of a file before its directory, because the app cuts off the end of a long
-- label. For a file in a directory, it also returns the name on its own.
local function label_text(pv)
	local dir, name = pv.title:match("^(.*)/([^/]+)$")
	if pv.kind == "text" or not dir or dir == "" then return pv.title end
	return name .. "  " .. dir, name
end

-- fetch gets the preview from the server, unless the block already has it. It
-- does nothing before the first draw, because the size isn't known until then.
local function fetch(self)
	local c = self.cache
	if c.closed or not c.w then return end
	local request = c.request
	if not request then
		c.pv, c.pv_for, c.pending = nil, nil, false
		return
	end
	local key = request.key .. "|" .. c.top .. "|" .. c.w .. "x" .. c.h
	if c.pv_for == key and not c.pending then return end
	local params = { width = c.w, height = c.h, top = c.top }
	for k, v in pairs(request.params) do params[k] = v end
	local t0 = now()
	local pv, err = server.call(request.method, params)
	server.debug_log(("lat preview pane pending=%s server_us=%d roundtrip_ms=%.2f"):format(
		tostring(pv and pv.pending), pv and pv.us or 0, (now() - t0) * 1000))
	pv = pv or { kind = "missing", title = "Preview", lines = { { { t = tostring(err):gsub("^bad_params: ", ""), s = "dim" } } } }
	c.pv, c.pv_for, c.pending = pv, key, pv.pending
	if pv.title and pv.title ~= "" then M.set_label(self, label_text(pv)) end
	if pv.pending and not c.retry then
		-- bat is still colouring the file, so ask again soon.
		c.retry = true
		self:after(0.03, function()
			c.retry = false
			if not c.pending then return end
			fetch(self)
			self:redraw()
		end)
	end
end

-- show(self, request, key_time) shows the content of a request, or nothing if
-- request is nil. key_time is the time of the key press that led to it. It is
-- optional, and only used in the debug log.
function M.show(self, request, key_time)
	local c = self.cache
	if (request and request.key) ~= (c.request and c.request.key) then c.top = 0 end
	c.request, c.key_time = request, key_time
	fetch(self)
	if not request then M.set_label(self, "Preview") end
	self:redraw()
end

-- scroll(self, unit, n) scrolls the preview by n lines or pages, or up if n is
-- negative. unit is "lines" or "pages". It can also be "top" or "bottom", to go
-- to that end of the text without n.
function M.scroll(self, unit, n)
	local c = self.cache
	local pv = c.pv
	if not pv then return end
	local at = c.top > 0 and c.top or pv.first or 1
	if unit == "lines" then at = at + n
	elseif unit == "pages" then at = at + (n < 0 and math.ceil(n * c.h) or math.floor(n * c.h))
	elseif unit == "top" then at = 1
	else at = pv.total or 1 end
	c.top = math.max(1, math.min(at, math.max(1, (pv.total or 0) - c.h + 1)))
	fetch(self)
	self:redraw()
end

-- request(a) returns the request for a file, a directory or some text. a has
-- the same fields as the arguments of the block's show method.
function M.request(a)
	return {
		method = "preview.get", params = a,
		key = table.concat({ a.directory or "", a.path or "", a.line or "", a.title or "", a.text or "" }, "\1"),
	}
end

-- The keys that scroll, with the arguments for scroll. The letters work only in
-- a preview on its own. Next to a picker, they go into the query.
local scroll_keys = {
	up = { "lines", -1 }, down = { "lines", 1 },
	pageup = { "pages", -1 }, pagedown = { "pages", 1 },
	["ctrl+u"] = { "pages", -0.5 }, ["ctrl+d"] = { "pages", 0.5 },
	home = { "top" }, ["end"] = { "bottom" },
}
local letter_keys = { k = { "lines", -1 }, j = { "lines", 1 }, g = { "top" }, G = { "bottom" }, space = { "pages", 1 } }

local function key(self, ev)
	local c = self.cache
	local picker = pickers[c.pair or ""]
	local by = scroll_keys[ev.key] or not picker and letter_keys[ev.key]
	if by then return M.scroll(self, by[1], by[2]) end
	if picker then picker.on_key(ev) end
end

-- The arguments of the show method. The block's options are the same.
local show_args = {
	path = { type = "string", description = "The file or directory to show. It can start with ~, or be relative to directory." },
	directory = { type = "string", description = "The directory that a relative path starts from." },
	line = { type = "integer", description = "The line to highlight and scroll to. The first line is 1." },
	text = { type = "string", description = "Text to show instead of a file." },
	title = { type = "string", description = "The name of the pane. The default is the path." },
}

local options = { pair = { type = "string", description = "For internal use by the picker." } }
for k, v in pairs(show_args) do options[k] = v end

rex.block_type({
	name = "dev.rexide.preview",
	title = "Preview",
	description = "Shows a file with syntax colours, a directory or some text.",
	options = { type = "object", properties = options },
	create = function(self)
		local c = self.cache
		server.check_debug()
		c.theme = paint.themed()
		c.top = 0
		local o = self.options or {}
		c.pair = o.pair
		if c.pair then
			panes[c.pair] = self
			if pickers[c.pair] then pickers[c.pair].on_attach(self) end
			return
		end
		-- Rex saves the state, so after a restart the block shows the same
		-- content again.
		local last = self.state and self.state.shown or o
		if last.path or last.text then c.request = M.request(last) end
	end,
	draw = function(self, frame)
		local c = self.cache
		if c.w ~= frame.width or c.h ~= frame.height then
			c.w, c.h = frame.width, frame.height
			-- A block can't call the server while it draws.
			self:after(0, function() fetch(self) self:redraw() end)
		end
		if c.pv and c.pv.lines then
			paint.preview(frame, c.theme, c.pv)
		elseif not c.request and not c.pair then
			frame:print(2, 1, paint.style(c.theme, "dim")("Nothing to show yet. Call the show method with a path or a text."))
		end
		if c.key_time then
			server.debug_log(("lat draw pane key_to_draw_ms=%.2f"):format((now() - c.key_time) * 1000))
			c.key_time = nil
		end
	end,
	key = key,
	on = {
		mouse = function(self, ev)
			if ev.kind == "wheel" then M.scroll(self, "lines", (ev.dy or 0) * 3) end
		end,
	},
	close = function(self)
		local c = self.cache
		c.closed = true
		if not c.pair or panes[c.pair] ~= self then return end
		panes[c.pair] = nil
		local picker = pickers[c.pair]
		if picker then picker.on_close() end
	end,
	methods = {
		show = {
			title = "Show",
			description = "Show another file, directory or text. Pass a path or a text.",
			args = { type = "object", properties = show_args },
			run = function(self, a)
				self.state = { shown = a, label = (self.state or {}).label }
				M.show(self, M.request(a))
			end,
		},
	},
})

return M
