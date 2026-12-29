-- rexide.nvim connects Neovim to rexide's picker.
--
-- A file that you pick over this Neovim opens in it, in the current window, a
-- split, a tab or the quickfix list. The plugin also provides the list for the
-- buffers picker.
--
--   require("rexide").setup()
--
-- The options are:
--
--   socket     the path of the server's socket. The default is the same path that rexide
--              uses.
--   block      the ID of the Rex block that Neovim runs in. The default is $REX_BLOCK. It
--              is not used inside neorex.
--
-- The plugin registers with the rexide server as a receiver for its Rex block.
-- It never starts the server. It connects when a server is running, and
-- connects again after the server has exited and restarted.
--
-- neorex shows each Neovim window in its own Rex block. Inside neorex, the
-- plugin registers all of these blocks, and a file opens in the window that it
-- was picked over. The plugin reads the blocks and windows from
-- vim.g.neorex_panes, and updates them on the User autocommand
-- NeorexPanesChanged.
--
-- The user can also send a pick to this Neovim from another app in the same Rex
-- session. It opens in the current window. The picker shows each Neovim's working
-- directory and current file, so the plugin registers again when they change.

local M = {}

local uv = vim.uv or vim.loop
local PROTOCOL = 1

-- The verbs and item kinds that this plugin accepts.
M.VERBS = { "edit", "split", "vsplit", "tab", "qflist" }
M.KINDS = { "file", "match", "range" }

-- The time to wait for neorex to set vim.g.neorex_panes, in milliseconds. If it
-- hasn't by then, setup warns that this neorex is too old.
M._panes_wait = 5000

-- pipe is the open connection, and connecting is one that has not opened yet.
local state = { opts = {}, pipe = nil, connecting = nil, buf = "", next_id = 0, pending = {}, retry = 0 }
M._state = state

local function socket_path()
	if state.opts.socket then return state.opts.socket end
	local dir = os.getenv("REXIDE_DIR")
	if not dir or dir == "" then
		local x = os.getenv("XDG_RUNTIME_DIR")
		if x and x ~= "" then
			dir = x .. "/rexide"
		else
			dir = "/tmp/rexide-" .. uv.getuid()
		end
	end
	return dir .. "/rexide.sock"
end
M.socket_path = socket_path

local function send(msg)
	if not state.pipe then return false end
	msg.v = PROTOCOL
	state.pipe:write(vim.json.encode(msg) .. "\n")
	return true
end

-- call sends a request to the server. cb(result, err) runs when it answers.
local function call(method, params, cb)
	state.next_id = state.next_id + 1
	local id = state.next_id
	state.pending[id] = cb
	if not send({ id = id, method = method, params = params or vim.empty_dict() }) then
		state.pending[id] = nil
		if cb then cb(nil, "not connected") end
	end
end
M.call = call

-- The methods that the server can call.

-- window_for returns the window neorex shows in `block`. Outside neorex, or
-- if that window has closed, it returns the current window.
local function window_for(block)
	for _, p in ipairs(vim.g.neorex_panes or {}) do
		if p.block == block and vim.api.nvim_win_is_valid(p.win) then return p.win end
	end
	return vim.api.nvim_get_current_win()
end

-- item_path returns an item's path. A relative path is joined to `root`, the
-- directory the picker searched.
local function item_path(it, root)
	local p = it.abspath
	if not p or p == "" then p = it.path end
	if p and p ~= "" and root and root ~= "" and not p:match("^/") then p = root .. "/" .. p end
	return p
end

-- locate finds the Rex block that shows `win`, and calls done(block).
--
-- neorex creates the pane for a new window only when Neovim is next idle. So
-- locate checks every 10 ms with a timer, because vim.wait would keep Neovim
-- busy. It gives up after `tries` checks, about a second by default, and calls
-- done(nil). That is before the server's own time limit.
local function locate(win, done, tries)
	if not vim.g.neorex then return done(state.opts.block or os.getenv("REX_BLOCK")) end
	for _, p in ipairs(vim.g.neorex_panes or {}) do
		if p.win == win then return done(p.block) end
	end
	tries = tries or 100
	if tries == 0 then return done(nil) end
	vim.defer_fn(function() locate(win, done, tries - 1) end, 10)
end

local open_cmd = { edit = "edit", split = "split", vsplit = "vsplit", tab = "tabedit" }

-- The handlers for the server's calls, by method name. A handler takes the
-- parameters and returns the result. If the result isn't ready yet, it returns a
-- function(done) instead, and calls done(result) later.
local methods = {}

-- open_items opens the items of a receiver.deliver call.
local function open_items(p)
	local items, how = p.items or {}, p.verb or "edit"
	local cmd = open_cmd[how]
	if not cmd and how ~= "qflist" then error("no verb " .. tostring(how)) end
	vim.api.nvim_set_current_win(window_for(p.block))
	if how == "qflist" then
		local list = {}
		for _, it in ipairs(items) do
			list[#list + 1] = {
				filename = item_path(it, p.root), lnum = it.line or 1, col = it.col or 1,
				end_lnum = it.end_line, text = it.text or "",
			}
		end
		vim.fn.setqflist({}, " ", { title = "rexide", items = list })
		vim.cmd("copen")
		return
	end
	for i, it in ipairs(items) do
		local path = item_path(it, p.root)
		if path and path ~= "" then
			-- Open the first item in the window, and add the others as
			-- buffers.
			if i == 1 then
				vim.cmd(cmd .. " " .. vim.fn.fnameescape(path))
				if it.line and it.line > 0 then
					pcall(vim.api.nvim_win_set_cursor, 0, { it.line, math.max(0, (it.col or 1) - 1) })
					vim.cmd("normal! zz")
				end
			else
				vim.cmd("badd " .. vim.fn.fnameescape(path))
			end
		end
	end
end

-- receiver.deliver opens items in this Neovim. Its parameters are:
--
--   block     the block that the pick was made over. The items open in its
--             window, or in the current window if block is empty.
--   verb      one of M.VERBS
--   items     the items to open
--   root      the directory that relative paths start from
--   expires   a Unix time in milliseconds. After it, the call is an error.
--   locate    if true, the result is { block }, where the items opened
methods["receiver.deliver"] = function(p)
	if p.expires then
		local sec, usec = uv.gettimeofday()
		if sec * 1000 + usec / 1000 > p.expires then error("the call has expired") end
	end
	open_items(p)
	if not p.locate then return vim.empty_dict() end
	local win = vim.api.nvim_get_current_win()
	return function(done)
		locate(win, function(block) done(block and { block = block } or vim.empty_dict()) end)
	end
end

-- buffers returns the listed buffers, with the one shown in `win` first.
local function buffers(win)
	local cur = vim.api.nvim_win_get_buf(win)
	local out = {}
	for _, b in ipairs(vim.api.nvim_list_bufs()) do
		if vim.bo[b].buflisted then
			local name = vim.api.nvim_buf_get_name(b)
			if name ~= "" then
				local line = vim.api.nvim_buf_get_mark(b, '"')[1]
				local e = {
					path = name, name = vim.fn.fnamemodify(name, ":t"),
					modified = vim.bo[b].modified, current = b == cur,
					line = b == cur and vim.api.nvim_win_get_cursor(win)[1] or (line > 0 and line or nil),
				}
				if e.current then table.insert(out, 1, e) else out[#out + 1] = e end
			end
		end
	end
	return { items = out }
end

-- source.list returns one of the lists that this plugin provides. Its
-- parameters are { name, block }.
methods["source.list"] = function(p)
	if p.name == "buffers" then return buffers(window_for(p.block)) end
	error("no source " .. tostring(p.name))
end

local function on_message(msg)
	if msg.method then
		-- This is a call from the server. Handle it on the main loop.
		vim.schedule(function()
			local fn = methods[msg.method]
			local reply = { id = msg.id }
			if not fn then
				reply.error = { code = "unknown_method", message = "no method " .. msg.method }
			else
				local ok, res = pcall(fn, msg.params or {})
				if ok and type(res) == "function" then
					return res(function(result) send({ id = msg.id, result = result }) end)
				end
				if ok then reply.result = res else reply.error = { code = "internal", message = tostring(res) } end
			end
			if msg.id then send(reply) end
		end)
		return
	end
	local cb = state.pending[msg.id]
	state.pending[msg.id] = nil
	if cb then
		vim.schedule(function() cb(msg.result, msg.error and msg.error.message) end)
	end
end

local function on_read(err, data)
	if err or not data then
		-- The server has exited or restarted, so try to connect again later.
		state.pipe:close()
		state.pipe = nil
		M._reconnect_later()
		return
	end
	state.buf = state.buf .. data
	while true do
		local nl = state.buf:find("\n", 1, true)
		if not nl then break end
		local line = state.buf:sub(1, nl - 1)
		state.buf = state.buf:sub(nl + 1)
		local ok, msg = pcall(vim.json.decode, line)
		if ok and type(msg) == "table" then on_message(msg) end
	end
end

-- pids returns the process IDs of this Neovim. Since version 0.10, Neovim's
-- interface runs as a separate process. If there is one, it is included,
-- because it is the process that runs in the terminal.
function M.pids()
	local out = { uv.os_getpid() }
	local ok, parent = pcall(vim.api.nvim_get_proc, uv.os_getppid())
	if ok and type(parent) == "table" and parent.name and parent.name:match("^nvim") then
		out[#out + 1] = parent.pid
	end
	return out
end

-- current_file returns the path of the current file, or nil if there is none. In
-- a special buffer, such as a terminal, it returns the last file.
local function current_file()
	if vim.bo.buftype == "" then state.file = vim.api.nvim_buf_get_name(0) end
	return state.file ~= "" and state.file or nil
end

local function register()
	state.sent_file = current_file()
	if vim.g.neorex then
		local blocks = {}
		for i, p in ipairs(vim.g.neorex_panes or {}) do blocks[i] = p.block end
		call("receiver.register", {
			-- No pids: the process in each block is neorex's helper, not this
			-- Neovim. Without pids, the server matches on blocks alone.
			kind = "neorex", name = "neorex", cwd = uv.cwd(), file = state.sent_file, blocks = blocks,
			verbs = M.VERBS, kinds = M.KINDS, sources = { "buffers" },
		})
		return
	end
	local block = state.opts.block or os.getenv("REX_BLOCK")
	call("receiver.register", {
		kind = "nvim", name = "Neovim", pids = M.pids(), cwd = uv.cwd(), file = state.sent_file,
		blocks = (block and block ~= "") and { block } or {},
		verbs = M.VERBS, kinds = M.KINDS, sources = { "buffers" },
	})
end

-- connect connects to the server and registers. It never starts a server,
-- because the picker does that. If none is running, it tries again later. It
-- does nothing while a connection is open or being made.
function M.connect()
	if state.pipe or state.connecting then return end
	local pipe = uv.new_pipe(false)
	state.connecting = pipe
	pipe:connect(socket_path(), function(err)
		if state.connecting ~= pipe then return end -- disconnect() closed it
		state.connecting = nil
		if err then
			pipe:close()
			M._reconnect_later()
			return
		end
		state.pipe, state.buf, state.retry = pipe, "", 0
		pipe:read_start(on_read)
		vim.schedule(register)
	end)
end

-- The server exits when it is idle, and starts again with the next picker.
-- Look for it every few seconds at first, and then once a minute.
function M._reconnect_later()
	if state.timer or state.stopped then return end
	state.retry = math.min(state.retry + 1, 12)
	state.timer = uv.new_timer()
	state.timer:start(state.retry * 5000, 0, function()
		state.timer:close()
		state.timer = nil
		M.connect()
	end)
end

-- disconnect closes the connection. The plugin does not connect again until
-- the next call to setup.
function M.disconnect()
	state.stopped = true
	if state.timer then state.timer:close() state.timer = nil end
	if state.pipe then state.pipe:close() state.pipe = nil end
	if state.connecting then state.connecting:close() state.connecting = nil end
end

-- setup connects to the server and keeps this Neovim registered. The options
-- are described at the top of this file.
function M.setup(opts)
	state.opts = opts or {}
	state.stopped = false
	M.connect()
	if vim.g.neorex then
		vim.defer_fn(function()
			if vim.g.neorex_panes ~= nil then return end
			vim.notify_once("rexide: this neorex is too old: picked files can't open in it. "
				.. "Update to a release after 0.3.3, which sets vim.g.neorex_panes.", vim.log.levels.WARN)
		end, M._panes_wait)
	end
	local group = vim.api.nvim_create_augroup("rexide", { clear = true })
	local function reregister()
		if state.pipe then register() end
	end
	-- Buffer names are shown relative to the working directory, so register
	-- again when it changes.
	vim.api.nvim_create_autocmd("DirChanged", { group = group, callback = reregister })
	-- The picker's list of editors shows the current file.
	vim.api.nvim_create_autocmd({ "BufEnter", "BufFilePost" }, { group = group, callback = function()
		if current_file() ~= state.sent_file then reregister() end
	end })
	-- Register again when neorex's panes change.
	vim.api.nvim_create_autocmd("User", { group = group, pattern = "NeorexPanesChanged", callback = reregister })
	vim.api.nvim_create_autocmd("VimLeavePre", { group = group, callback = M.disconnect })
end

return M
