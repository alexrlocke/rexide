-- rexide.picker is a fast picker for Rex. This module is its API for Rex's
-- init.lua:
--
--   local pick = require("rexide.picker")
--   pick.setup({ bin = "/path/to/rexide", bind = { files = "ctrl+alt+f" } })
--   pick.adapter("claude", { enter = { file = { submit = "@{relpath} " } } })
--   pick.source("todo", { extends = "grep", search = "TODO|FIXME" })
--
-- setup registers the picker block and an action for each source:
-- rexide_files, rexide_grep, rexide_buffers, rexide_recent and
-- rexide_git_status. Each source that you add gets an action too. The action
-- rexide_resume opens the last picker again, and rexide_pick opens the source
-- named in its source argument.
--
-- See docs/configure.md and docs/editors.md for the options.

local layout = require("rexide.picker.layout")
local adapters = require("rexide.picker.adapters")
local keymod = require("rexide.picker.keys")
local channel = require("rexide.picker.channel")
local focus = require("rexide.picker.focus")

local M = {}

M.VERSION = require("rexide.picker.version")
M.FLAVOR = "dev.rexide.picker"

local state = {
	bin = "rexide",
	opts = {},
	sources = {},
	order = {},
	adapters = {},
	actions = {},
	callbacks = {},
	next_cb = 0,
	next_pair = 0,
	setup = false,
}

-- The layout of the sources that usually have a short list.
local small_layout = { width = 0.5, height = 0.4, preview = false }

-- The built-in sources. A source is a table of picker options.
M.builtin_sources = {
	files = { source = "files", title = "Files" },
	grep = { source = "grep", title = "Grep" },
	buffers = { source = "buffers", title = "Buffers", layout = small_layout },
	recent = { source = "recent", title = "Recent" },
	git_status = { source = "git_status", title = "Git Status" },
	select = { source = "items", title = "Select", layout = small_layout },
}
local builtin_order = { "files", "grep", "buffers", "recent", "git_status" }

-- The default options for setup.
local defaults = {
	matcher = { smartcase = true, filename_bonus = true, frecency = true },
	formatters = { file = { filename_first = false, truncate = "left", icons = false } },
	hidden = false,
	ignored = false,
	follow = false,
}

-- merge returns a with the values of b on top. It merges nested tables too, and
-- treats a list as a table with numbers as its keys.
local function merge(a, b)
	if type(b) ~= "table" then return b end
	local out = {}
	for k, v in pairs(type(a) == "table" and a or {}) do out[k] = v end
	for k, v in pairs(b) do out[k] = merge(out[k], v) end
	return out
end

local function log(...)
	local t = {}
	for i = 1, select("#", ...) do t[#t + 1] = tostring(select(i, ...)) end
	io.stderr:write("rexide: " .. table.concat(t, " ") .. "\n")
end

-- start(replace) runs the server as a detached process, so that it outlives
-- the action that started it. If a server is already running, the new one
-- exits, unless replace is true.
function M.start(replace)
	local o = state.opts
	local argv = { state.bin, "serve", "--log=auto" }
	if replace then argv[#argv + 1] = "--replace" end
	if o.rg then argv[#argv + 1] = "--rg=" .. o.rg end
	if o.bat then argv[#argv + 1] = "--bat=" .. o.bat end
	if o.idle then argv[#argv + 1] = "--idle=" .. o.idle end
	if o.debug then argv[#argv + 1] = "--debug" end
	local ok, err = pcall(rex.exec.start, argv, { detach = true })
	if not ok then log("can't start the server:", err) end
	return ok
end

local ch
local function server()
	if ch then return ch end
	local c, err = channel.connect({ bin = state.bin, version = M.VERSION, name = "config", start = M.start })
	if not c then return nil, err end
	ch = c
	return ch
end
M.server = server

-- source(name, opts) adds a source and an action named rexide_<name> that
-- opens it. The options are the same as for setup, plus:
--
--   extends   the name of a source to start from
--   cmd       a command that prints one item per line. Set as = "file" if they are paths.
--   items     a list of items: strings, or tables such as { text, path, line }
--   fn        a function(origin) that returns items when the picker opens
--   search    a fixed pattern for grep, which turns live mode off
--   confirm   what Enter does: a function(items, origin), or an adapter entry
--   actions   a table of { name = function(items, origin) } that keys can use
function M.source(name, opts)
	assert(type(name) == "string" and name:match("^[%w_]+$"), "rexide: a source needs a name of letters, digits and _")
	opts = opts or {}
	if not state.sources[name] and not M.builtin_sources[name] then state.order[#state.order + 1] = name end
	state.sources[name] = opts
	if state.setup then M._action(name) end
end

-- adapter(name, opts) adds an adapter for an app, or changes the built-in one
-- of that name. The main options are match, which selects the process, enter,
-- which has an entry for each kind of item, and chunk. See adapters.lua for
-- details.
function M.adapter(name, opts)
	opts = opts or {}
	opts.name = name
	for i, p in ipairs(state.adapters) do
		if p.name == name then
			state.adapters[i] = opts
			return
		end
	end
	state.adapters[#state.adapters + 1] = opts
end

-- action(name, fn) adds an action that picker keys can use. It calls fn(items,
-- origin).
function M.action(name, fn)
	state.actions[name] = fn
end

-- resolve(name) returns the full options of a source. They combine the
-- defaults, the options from setup, the sources that it extends and its own
-- options.
function M.resolve(name)
	local seen = {}
	local function go(n)
		if seen[n] then error("rexide: sources extend each other in a loop: " .. n, 0) end
		seen[n] = true
		local s = state.sources[n] or M.builtin_sources[n]
		if not s then error("rexide: no source " .. tostring(n), 0) end
		local base = {}
		if s.extends then base = go(s.extends)
		elseif state.sources[n] and M.builtin_sources[n] then base = M.builtin_sources[n] end
		local own = {}
		for k, v in pairs(s) do own[k] = v end
		own.extends = nil
		local out = merge(base, own)
		out.layout = layout.combine(base.layout, s.layout)
		return out
	end
	local src = go(name)
	if not src.source then
		if src.cmd then src.source = "cmd"
		elseif src.items or src.fn then src.source = "items"
		else src.source = name end
	end
	local g = state.opts
	local out = merge(merge(defaults, {
		matcher = g.matcher, formatters = g.formatters,
		hidden = g.hidden, ignored = g.ignored, follow = g.follow,
		keys = g.keys,
	}), src)
	out.layout = layout.combine(g.layout, src.layout)
	out.name = name
	return out
end

-- find_block returns the block with the given ID in a session view, followed
-- by its rectangle and its layer.
local function find_block(view, id)
	for _, w in ipairs(view and view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do
				if b.block_id == id then
					-- Find the block's rectangle in the layout tree.
					local rect
					local function walk(n)
						if not n then return end
						if n.block_id == id then rect = n.rect return end
						if n.split then walk(n.split.before) walk(n.split.after) end
					end
					walk(l.layout)
					if not rect and l.bounds then rect = l.bounds end
					return b, rect, l
				end
			end
		end
	end
end

function M.origin(ctx)
	-- client is the app that opened the picker.
	local o = { block = ctx.block_id, session = ctx.session_id, client = ctx.client_id }
	if not ctx.block_id then return o end
	local ok, p = pcall(function() return rex.block(ctx.block_id):process({}) end)
	if ok and type(p) == "table" then
		local fg = p.foreground or p.child or {}
		-- If rexide itself is running here, as in "rexide pick", use the
		-- program that ran it. This is its nearest ancestor. The terminal's
		-- child is only a fallback, because on macOS it is login and not the
		-- shell.
		if fg.name == "rexide" then
			local up = p.ancestors and p.ancestors[1] or p.child
			if up then fg = up end
		end
		o.name, o.argv0, o.path, o.invoked_path, o.cwd = fg.name, fg.argv0, fg.path, fg.invoked_path, fg.cwd
		o.pids = {}
		if fg.pid then o.pids[#o.pids + 1] = fg.pid end
		if p.child and p.child.pid and p.child.pid ~= fg.pid then o.pids[#o.pids + 1] = p.child.pid end
		-- An empty table would be encoded as a JSON object.
		if #o.pids == 0 then o.pids = nil end
		o.home = p.home
		if (not o.cwd or o.cwd == "") and p.child then o.cwd = p.child.cwd end
		o.terminal = true
	end
	return o
end

-- window returns the size of the window around a block, in cells. It divides
-- the size of the block by the block's share of the window.
local function window(ctx, view)
	local cols, rows = 120, 40
	if not ctx.block_id then return cols, rows end
	local _, rect = find_block(view, ctx.block_id)
	local ok, size = pcall(function() return rex.block(ctx.block_id):size({}) end)
	if ok and type(size) == "table" and size.columns and rect and rect[3] and rect[3] > 0 then
		cols = math.floor(size.columns / rect[3] + 0.5)
		rows = math.floor(size.rows / math.max(rect[4], 0.05) + 0.5)
	end
	return cols, rows
end

local function kind_of(src)
	if src.source == "grep" then return "match" end
	if src.source == "items" then return src.kind or "item" end
	if src.source == "cmd" and src.as ~= "file" then return src.as == "grep" and "match" or "item" end
	return "file"
end

local function items_of(list)
	local out = {}
	for i, it in ipairs(list or {}) do
		if type(it) == "string" then out[i] = { text = it } else out[i] = it end
	end
	return out
end

-- open(name, ctx, args) opens a source over the block ctx.block_id. The
-- optional args are root, query, layout, token, resume and print.
function M.open(name, ctx, args)
	args = args or {}
	local src = M.resolve(name)
	local okv, view = pcall(rex.call, "session.view", { session_id = ctx.session_id })
	if not okv then view = nil end
	local origin = M.origin(ctx)
	if view then
		local b = find_block(view, ctx.block_id)
		if b then origin.flavor = b.flavor end
	end
	local cols, rows = window(ctx, view)
	local adapter = adapters.find(origin, state.adapters) or {}
	local kind = kind_of(src)
	local hint = args.print and "⏎ print" or ("⏎ " .. adapters.describe(adapter, kind))
	if src.confirm then hint = "⏎ " .. (src.confirm_hint or src.title or name) end
	-- If an app is registered for the block, it takes Enter. The block updates
	-- the hint when the server names that app.
	local receiver_hint = not args.print and not src.confirm

	local l = layout.combine(src.layout, args.layout)
	-- Two panes side by side need a window that is wide enough to read them.
	l.side = l.side or (cols >= 100 and "right" or "bottom")
	-- This ID connects the picker to its preview. See preview.lua. The time makes it
	-- different from the IDs that were used before the config was last loaded.
	state.next_pair = state.next_pair + 1
	local pair = os.time() .. "-" .. state.next_pair

	local root = args.root or src.root
	if type(root) == "function" then root = root(origin) end
	local items = src.items
	if src.fn then items = src.fn(origin) end
	local fmt = (src.formatters or {}).file or {}
	local spec = {
		source = src.source, name = name, title = src.title, root = root,
		cmd = src.cmd, args = src.args, search = src.search, items = items and items_of(items) or nil,
		as = src.as, live = src.live, hidden = src.hidden, ignored = src.ignored, follow = src.follow,
		regex = src.regex, matcher = src.matcher,
		format = { filename_first = fmt.filename_first, truncate = fmt.truncate, icons = fmt.icons },
		filter = src.filter, preview = src.preview,
	}
	if spec.source == "grep" and spec.live == nil then spec.live = spec.search == nil end
	local config = {
		spec = spec, layout = l, cols = cols, rows = rows, bounds = layout.bounds(l, cols, rows), pair = pair,
		keys = keymod.build(src), origin = origin, adapter = adapter.name,
		hint = hint, receiver_hint = receiver_hint, kind = kind, title = src.title, token = args.token,
		resume = args.resume, query = args.query, prompt = src.prompt or state.opts.prompt,
		source = name, session_id = ctx.session_id, print = args.print,
	}
	local picker = { block = { flavor = M.FLAVOR, label = src.title, options = { config = rex.json.encode(config) } } }
	local node, picker_first = picker, true
	-- A list of items has a preview only if the source asks for one.
	if l.shown ~= false and (spec.source ~= "items" or src.preview) then
		local split, preview = layout.split(l), layout.preview_block(pair)
		picker_first = split.side == "after"
		node = { split = {
			direction = split.direction, ratio = split.ratio,
			before = picker_first and picker or preview, after = picker_first and preview or picker,
		} }
	end
	local res, err = rex.call("session.new_layer", {
		session_id = ctx.session_id, bounds = config.bounds, focus = true, layout = node,
	})
	if not res then
		if tostring(err):find("flavor not found", 1, true) then
			-- Rex does not support Lua blocks, or the picker's plugin has not
			-- started.
			err = "this Rex server has no picker block: rexide needs Rex server 1.1.0-preview.2 or later (Lua blocks)"
		end
		error("rexide: can't open the picker: " .. tostring(err), 0)
	end
	-- Let the app that shows the session set the size of the block. Only the
	-- owner of a block can size it.
	rex.call("session.disown_block", { session_id = ctx.session_id, block_ids = res.block_ids })
	local ids = res.block_ids
	if not picker_first then
		-- Rex focuses the first block, which is the preview. Focus the picker, and
		-- return its ID first.
		ids = { ids[2], ids[1] }
		rex.call("session.focus_block", { session_id = ctx.session_id, block_id = ids[1] })
	end
	return { block_ids = ids }
end

-- Sinks: what happens to the chosen items.

local function insert(origin, text, chunk)
	if not origin.block then return false, "no block to insert into" end
	local b = rex.block(origin.block)
	for _, piece in ipairs(adapters.chunks(text, chunk)) do
		b:input({ parts = { { paste = piece } } })
	end
	return true
end

-- The verb that each action sends to an app registered for the block.
M.verbs = {
	confirm = "edit", open = "edit", open_split = "split", open_vsplit = "vsplit",
	open_tab = "tab", qflist = "qflist",
}

-- receive passes items to the app registered for the origin's block, through
-- the server. It returns the name of the app, or nil if no app took them.
local function receive(origin, items, verb, kind, root)
	local s = server()
	if not s then return nil end
	local res, err = s:call("receiver.deliver", {
		block = origin.block, pids = origin.pids, verb = verb, kind = kind, items = items, root = root,
	})
	if err then log("receiver.deliver:", err) end
	if res and res.delivered then return res.name or res.kind or "app" end
end

-- A target is where a pick goes, if not to the app under the picker. It is an
-- editor or a coding agent, and either a new one or one that is already running.
-- The user chooses it with cycle_target.

-- The kinds of receiver that can be the target of a pick made elsewhere.
local target_kinds = { nvim = true, neorex = true }

local no_editor = "no editor: set $VISUAL, or editor in setup"

-- _editor() returns the command template of the new editor and its name, or nil
-- if no editor is set. It uses the editor option, then $VISUAL, then $EDITOR.
--
-- Rex's server often runs without the variables that the user's shell sets, so
-- _editor asks the shell for them and remembers the answer.
function M._editor()
	local e = state.opts.editor or state.shell_editor
	if type(e) == "table" then return e, adapters.basename(e[1]) end
	if not e then
		local r = rex.exec.session({ "sh", "-c", 'printf %s "${VISUAL:-$EDITOR}"' }, { interactive = true, timeout = 5 })
		e = r and r.ok and r.output:match("%S[^\n]*")
		if not e then return nil end
		state.shell_editor = e
	end
	-- The string may have arguments and quotes, so let a shell run it. Most
	-- terminal editors accept a line as +N.
	return { "sh", "-c", "exec " .. e .. ' "$@"', "sh", "+{line}", "{path}" }, adapters.basename(e:match("%S+"))
end

-- running_editors(origin, blocks) returns the editors that run in the given
-- blocks, except the one under the picker. Each is { id, name, title, cwd,
-- detail }, where detail is the file that it shows.
local function running_editors(origin, blocks)
	local out = {}
	local s = server()
	if not s then return out end
	local res, err = s:call("receiver.list", { blocks = blocks, block = origin.block, pids = origin.pids })
	if err then log("receiver.list:", err) end
	for _, r in ipairs(res and res.receivers or {}) do
		if target_kinds[r.kind] then
			local title = r.name .. " (" .. adapters.basename(r.cwd) .. ")"
			out[#out + 1] = { id = r.id, name = r.name, title = title, cwd = r.cwd, detail = r.file }
		end
	end
	return out
end

-- agent_in(block, session) looks for a coding agent in the foreground of a block.
-- It returns the agent's adapter and the block's origin, or nil if there is none.
local function agent_in(block, session)
	local o = M.origin({ block_id = block, session_id = session })
	local adapter = adapters.find(o, state.adapters)
	if adapter and adapter.agent then return adapter, o end
end

-- is_blocked(origin) reports whether the program in the origin's block is waiting
-- for the user, for example to give a permission. It relies on the status that
-- the program reports to Rex, so it returns false for one that reports none.
local function is_blocked(origin)
	local res = rex.block(origin.block):program_status({}) or {}
	for _, r in ipairs(res.records or {}) do
		if r.state == "blocked" and r.owner and r.owner.pid == origin.pids[1] then return true end
	end
	return false
end

-- new_agent(origin) returns the adapter for the program in the agent option, and
-- the name to show for it. The option must be set.
local function new_agent(origin)
	local path = state.opts.agent[1]
	local program = adapters.basename(path)
	local adapter = adapters.find({ name = program, argv0 = program, path = path, cwd = origin.cwd }, state.adapters)
	return adapter, adapter.title or program
end

-- running_agents(origin, blocks, kind) returns the coding agents that run in the
-- given blocks, except the one under the picker. Each is { block, name, title,
-- cwd, detail, hint }, where detail is the title of the terminal, and hint is the
-- footer text for an item of the given kind.
local function running_agents(origin, blocks, kind)
	local out = {}
	for _, id in ipairs(blocks) do
		local adapter, o
		if id ~= origin.block then adapter, o = agent_in(id, origin.session) end
		if adapter then
			local name, cwd = adapter.title or o.name, o.cwd or ""
			local title = name .. " (" .. adapters.basename(cwd) .. ")"
			out[#out + 1] = { block = id, name = name, title = title, cwd = cwd,
				detail = (rex.block(id):title({}) or {}).title,
				hint = adapters.describe({ title = title, enter = adapter.enter }, kind) }
		end
	end
	return out
end

-- targets(origin, kind) returns the targets for a picker over origin that lists
-- items of the given kind:
--
--   new_editor        { name } of the new editor, or nil if no editor is set
--   no_editor         the message to show if new_editor is nil
--   running_editors   the list from running_editors
--   running_agents    the list from running_agents
--   new_agent         { hint } of the new agent, or nil if no agent is set
local function targets(origin, kind)
	local editor, name = M._editor()
	local blocks = {}
	local view = rex.call("session.view", { session_id = origin.session })
	for _, w in ipairs(view and view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do blocks[#blocks + 1] = b.block_id end
		end
	end
	local out = {
		new_editor = editor and { name = name }, no_editor = no_editor,
		running_editors = running_editors(origin, blocks), running_agents = running_agents(origin, blocks, kind),
	}
	if state.opts.agent then
		local adapter, title = new_agent(origin)
		out.new_agent = { hint = adapters.describe({ title = "new " .. title, enter = adapter.enter }, kind) }
	end
	return out
end

-- open_pane runs a command in a pane beside the origin, or in a new tab if the
-- verb is "tab". It returns a result for the picker, as M.deliver does.
local function open_pane(origin, verb, name, command)
	local pane = { block = {
		flavor = "com.superlogical.terminal.shell", label = name,
		options = {
			command = command, cwd = origin.cwd,
			-- If the program fails within this time, Rex keeps the pane open
			-- so that the user can read the error. The default is too short
			-- for a shell that starts slowly.
			exit = { quick_exit_threshold_ms = 1000 },
		},
	} }
	local res, err
	if verb == "tab" then
		res, err = rex.call("session.new_window", { session_id = origin.session, focus = true, window_label = name, layout = pane })
	else
		res, err = rex.call("session.new_split", {
			session_id = origin.session, anchor_id = origin.block, focus = true, layout = pane,
			direction = verb == "split" and "vertical" or "horizontal", side = "after",
		})
	end
	if not res then return { notice = "can't open " .. name .. ": " .. tostring(err), keep = true } end
	-- Let the app that shows the session set the size, as for the picker.
	rex.call("session.disown_block", { session_id = origin.session, block_ids = res.block_ids })
	if verb == "tab" then focus.block(origin.session, res.block_ids[1], origin.client) end
	-- When a split closes, Rex returns the focus to the origin. It doesn't do
	-- that for a tab, so tell the picker about the tab.
	return { tab = res.window_id }
end

-- open_new_editor opens the items in a new editor. It returns a result for the picker,
-- as M.deliver does.
local function open_new_editor(origin, items, verb)
	local editor, name = M._editor()
	if not editor then return { notice = no_editor, keep = true } end
	if verb == "qflist" then return { notice = "a new editor takes no quickfix list", keep = true } end
	return open_pane(origin, verb, name, adapters.editor_command(editor, items))
end

-- open_new_agent starts a new agent with the items in its prompt. The agent's
-- adapter sets their form. The prompt isn't submitted, even if the adapter's entry
-- is a submit. It returns a result for the picker, as M.deliver does.
local function open_new_agent(origin, items, verb)
	local adapter, name = new_agent(origin)
	local entry = adapters.entry(adapter, items[1].kind)
	local _, value = adapters.sink(entry)
	local prompt = adapters.text(entry, value, items, origin)
	local command = {}
	for i, arg in ipairs(state.opts.agent) do
		-- "%" is special in a replacement string, but not in a function's result.
		command[i] = arg:gsub("{prompt}", function() return prompt end)
	end
	return open_pane(origin, verb, name, command)
end

-- open_running_editor opens the items in the running editor `target`, and moves the
-- focus to it. It returns a result for the picker, as M.deliver does.
local function open_running_editor(origin, items, verb, target, root)
	local s, serr = server()
	if not s then return { notice = tostring(serr), keep = true } end
	local res, err = s:call("receiver.deliver", { id = target.id, verb = verb, kind = items[1].kind, items = items, root = root })
	if err then
		-- If Vim raised the error, show only its own message, such as "E37: No
		-- write since last change". Name the editor as the footer does.
		local vim_error = err:match("E%d+: [^\n]*")
		local msg = vim_error and target.title .. ": " .. vim_error or err:gsub("^%w+: " .. target.name, target.title)
		return { notice = msg, keep = true }
	end
	if not res or not res.delivered then return { notice = target.title .. " has closed", keep = true } end
	focus.block(origin.session, res.block, origin.client)
	return {}
end

-- send_to_agent gives the items to the running agent `target`, as Enter does over
-- that agent, and moves the focus to it. It ignores which key was pressed, because
-- an agent has no splits or tabs. It returns a result for the picker, as M.deliver does.
local function send_to_agent(ctx, origin, items, target, root)
	-- The agent may have quit since the picker listed it. Don't type into the
	-- shell that it leaves behind.
	local adapter, there = agent_in(target.block, origin.session)
	if not adapter then return { notice = target.title .. " is no longer running", keep = true } end
	-- The agent would take the text as the answer to its question.
	if is_blocked(there) then return { notice = target.title .. " is waiting for an answer", keep = true } end
	local result = M.deliver(ctx, { items = items, root = root, origin = there })
	focus.block(origin.session, target.block, origin.client)
	return result
end

-- open_items opens files with Rex itself, next to the origin.
local function open_items(ctx, origin, items)
	local list = {}
	for _, it in ipairs(items) do
		if it.abspath and it.abspath ~= "" then list[#list + 1] = { path = it.abspath, kind = "file" } end
	end
	if #list == 0 then return false end
	local ok, err = pcall(rex.call, "session.open_items", { session_id = ctx.session_id or origin.session, items = list, opener = origin.block })
	if not ok then log("open_items:", err) end
	return ok
end

-- deliver(ctx, args) runs an action on the chosen items. If the user chose a
-- target and the action opens items, they go to that target. Otherwise it uses
-- the first of these that applies:
--
--   1. The source's own action or confirm function.
--   2. The app registered for the block, if it accepts the action's verb.
--   3. The adapter that matches the process in the block.
--   4. The default adapter.
--
-- args.target is an editor from running_editors, an agent from running_agents,
-- { new_editor = true } or { new_agent = true }. The result is a table with these
-- optional fields:
--
--   notice      a message for the user
--   keep        true to keep the picker open
--   tab         the ID of the tab that a new editor or agent opened in
function M.deliver(ctx, args)
	local items = args.items or {}
	local src = args.source and pcall(M.resolve, args.source) and M.resolve(args.source) or {}
	local before = args.origin or {}
	if args.print then return {} end
	-- The app in the block may have changed since the picker opened.
	local origin = M.origin({ block_id = before.block, session_id = before.session, client_id = before.client })
	for k, v in pairs(before) do if origin[k] == nil then origin[k] = v end end
	local adapter = adapters.find(origin, state.adapters) or {}
	local notice
	if args.adapter and adapter.name ~= args.adapter then
		notice = "→ " .. (adapter.title or adapter.name) .. " (was " .. args.adapter .. ")"
	end
	local action = args.action or "confirm"
	local kind = items[1] and items[1].kind or "item"

	if args.target and M.verbs[action] then
		local root = args.root or origin.cwd
		for _, it in ipairs(items) do
			it.abspath = it.abspath or (it.path:match("^/") and it.path or root .. "/" .. it.path)
			it.kind = it.kind or "file"
		end
		if args.target.block then return send_to_agent(ctx, origin, items, args.target, root) end
		if args.target.id then return open_running_editor(origin, items, M.verbs[action], args.target, root) end
		if args.target.new_agent then return open_new_agent(origin, items, M.verbs[action]) end
		return open_new_editor(origin, items, M.verbs[action])
	end

	local fn = (src.actions or {})[action] or state.actions[action]
	if fn then
		fn(items, origin)
		return { notice = notice }
	end
	if action == "confirm" and type(src.confirm) == "function" then
		src.confirm(items, origin)
		return { notice = notice }
	end
	if action == "confirm" and type(src.confirm) == "string" and state.callbacks[src.confirm] then
		state.callbacks[src.confirm](items, origin)
		return { notice = notice }
	end

	-- An app registered for the block comes before any adapter.
	local verb = M.verbs[action]
	if verb and not (action == "confirm" and type(src.confirm) == "table") then
		if receive(origin, items, verb, kind, args.root) then return {} end
	end

	local entry
	if action == "confirm" then
		entry = type(src.confirm) == "table" and src.confirm or adapters.entry(adapter, kind)
	elseif action == "insert_plain" then
		entry = { insert = kind == "item" and "{text}" or "{relpath}" }
	elseif action == "open" or action == "open_split" or action == "open_vsplit" or action == "open_tab" then
		entry = { open = verb }
	elseif action == "qflist" then
		entry = { insert = kind == "item" and "{text}" or "{relpath|sh}", join = " " }
	else
		return { notice = "no action " .. action }
	end
	if not entry then return { notice = "nothing to do for " .. kind } end

	local sink, value = adapters.sink(entry)
	local who = adapter.title or adapter.name
	if adapter.editor and (sink == "insert" or sink == "submit") then
		-- An editor would treat the text as commands, so never type into one.
		return { notice = "not typed into " .. who .. (adapter.plugin ~= false and ": Enter opens files there" or "") }
	end
	if sink == "run" then
		value(items, origin)
	elseif sink == "open" then
		local how = value == true and "edit" or value
		-- The adapter's entry may ask for a different verb from the one tried
		-- above.
		if how ~= verb and receive(origin, items, how, kind, args.root) then return { notice = notice } end
		if adapter.editor then
			-- Do not type into the editor or open the file somewhere
			-- unexpected.
			if adapter.plugin == false then return { notice = "rexide has no plugin for " .. who } end
			return { notice = who .. " here isn't registered: load rexide's editor plugin" }
		end
		if not open_items(ctx, origin, items) then
			return { notice = "nothing here opens files" }
		end
	elseif sink == "print" then
		return { notice = notice }
	elseif sink == "insert" or sink == "submit" then
		local text = adapters.text(entry, value, items, origin)
		insert(origin, text, adapter.chunk)
		if sink == "submit" then
			-- Send Enter separately. If it arrives together with the text,
			-- Claude Code treats it as part of the paste.
			rex.block(origin.block):input({ parts = { { key = "enter" } } })
		end
	end
	return { notice = notice }
end

-- select(ctx, items, opts, on_choice) opens a picker with a list of items. It
-- calls on_choice(item, origin, items) with the first chosen item and the full
-- list of chosen items. It does not call on_choice if the user cancels.
function M.select(ctx, items, opts, on_choice)
	opts = opts or {}
	state.next_cb = state.next_cb + 1
	local id = "cb" .. state.next_cb
	state.callbacks[id] = function(chosen, origin) on_choice(chosen[1], origin, chosen) end
	local name = "_select_" .. state.next_cb
	state.sources[name] = merge({ extends = "select" }, {
		title = opts.title or opts.prompt, items = items, confirm = id, layout = opts.layout, kind = opts.kind,
	})
	state.sources[name].extends = "select"
	return M.open(name, ctx, {})
end

-- resume(ctx) opens the last picker again, with its query.
function M.resume(ctx)
	local s = server()
	local last = s and s:call("picker.resume", {})
	local name = last and last.spec and last.spec.name
	if not name or name == "" or not pcall(M.resolve, name) then name = "files" end
	return M.open(name, ctx, { resume = true })
end

-- Actions and key bindings.

function M._action(name)
	local src = state.sources[name] or M.builtin_sources[name] or {}
	rex.action({
		name = "rexide_" .. name,
		title = "Pick: " .. (src.title or name:gsub("_", " ")),
		description = "Open rexide's " .. name .. " picker.",
		keywords = "rexide picker " .. name:gsub("_", " "),
		category = "Picker",
		args = { type = "object", properties = {
			root = { type = "string" }, query = { type = "string" }, layout = { type = "object" },
			token = { type = "string" }, print = { type = "boolean" },
		} },
		run = function(ctx, args) return M.open(name, ctx, args) end,
	})
end

local function binds(bind)
	if bind == false then return end
	bind = bind or {
		files = "ctrl+alt+f", grep = "ctrl+alt+g", buffers = "ctrl+alt+b",
		git_status = "ctrl+alt+c", resume = "ctrl+alt+r",
	}
	-- Bind keys to functions and not to action names. A client runs a named
	-- action on its own bundled server, but sends a key bound to a function to
	-- the server that owns the pane. This lets the keys work from an app on
	-- another machine.
	for name, key in pairs(bind) do
		if key then
			local source = name
			rex.bind(key, function(ctx)
				if source == "resume" then M.resume(ctx) else M.open(source, ctx, {}) end
				return true
			end)
		end
	end
end

-- setup(opts) configures and starts rexide. All options are optional:
--
--   bin         the rexide binary (default: "rexide" on PATH)
--   rg, bat     the rg and bat binaries that the server runs
--   layout      where the input and the preview go, and the size of the picker:
--               { input, preview, width, height, preview_size }. See "Layout" in
--               docs/configure.md.
--   matcher     { smartcase, filename_bonus, frecency }
--   formatters  { file = { filename_first, truncate, icons } }
--   hidden, ignored, follow
--               whether each of these toggles starts on
--   editor      the command for a new editor, which Ctrl+Y offers. It is a list
--               such as { "neorex", "+{line}", "{path}" }, or a string to run
--               as "EDITOR +LINE FILE..." (default: $VISUAL, then $EDITOR)
--   agent       the command for a new coding agent. It is a list such as
--               { "claude", "--prefill", "{prompt}" }, where {prompt} stands for
--               the chosen files. Ctrl+Y offers a new agent only if this is set.
--   keys        { ["ctrl+e"] = "insert_plain", ["ctrl+t"] = false, ... }
--   sources     { name = options }, as for source()
--   adapters    { name = options }, as for adapter()
--   bind        { files = "ctrl+alt+f", ... }, or false for no keys
--   theme       { match = { fg = 5, bold = true }, ... }. See "Colours" in
--               docs/configure.md.
--   prompt      the text before the input (default: "❯ ")
--   start       set to false to start the server only when it is first needed
function M.setup(opts)
	opts = opts or {}
	state.opts = opts
	state.bin = opts.bin or state.bin
	if opts.profiles then log("setup: profiles are adapters now: setup({ adapters = ... }), pick.adapter(name, opts)") end
	for name, s in pairs(opts.sources or {}) do M.source(name, s) end
	for name, p in pairs(opts.adapters or {}) do M.adapter(name, p) end
	if opts.start ~= false then M.start(false) end
	-- Both blocks need these options. They are settings of the plugin, because the
	-- preview can also open without a picker.
	rex.plugin({ name = "rexide_picker", module = "rexide.picker.block",
		settings = { bin = state.bin, version = M.VERSION, theme = opts.theme } })

	rex.action({
		name = "rexide_picker_start",
		title = "Picker: start the server",
		description = "Start the rexide server (the picker does this itself).",
		category = "Picker",
		args = { type = "object", properties = { replace = { type = "boolean" } } },
		run = function(ctx, args) M.start(args and args.replace) return {} end,
	})
	rex.action({
		name = "rexide_picker_deliver",
		title = "Picker: deliver (internal)",
		description = "Used by the picker block: act on chosen items for the app they were picked in.",
		category = "Picker",
		run = function(ctx, args) return M.deliver(ctx, args or {}) end,
	})
	rex.action({
		name = "rexide_picker_targets",
		title = "Picker: targets (internal)",
		description = "Used by the picker block: list the editors and agents that a pick can go to.",
		category = "Picker",
		run = function(ctx, args) return targets(args.origin, args.kind) end,
	})
	rex.action({
		name = "rexide_pick",
		title = "Pick…",
		description = "Open a rexide picker by name: args { source = NAME }.",
		category = "Picker",
		args = { type = "object", properties = {
			source = { type = "string" }, root = { type = "string" }, query = { type = "string" },
			layout = { type = "object" }, token = { type = "string" }, print = { type = "boolean" },
		} },
		run = function(ctx, args)
			args = args or {}
			if args.source == "resume" then return M.resume(ctx) end
			return M.open(args.source or "files", ctx, args)
		end,
	})
	rex.action({
		name = "rexide_resume",
		title = "Pick: resume",
		description = "Reopen the last picker, with its query.",
		category = "Picker",
		run = function(ctx) return M.resume(ctx) end,
	})
	rex.action({
		name = "rexide_picker_adapter",
		title = "Picker: which adapter",
		description = "Report the app adapter the focused block matches (rexide doctor asks).",
		category = "Picker",
		run = function(ctx)
			local o = M.origin(ctx)
			local p = adapters.find(o, state.adapters) or {}
			return { adapter = p.name, hint = adapters.describe(p, "file"), origin = o, version = M.VERSION, bin = state.bin }
		end,
	})
	state.setup = true
	for _, name in ipairs(builtin_order) do M._action(name) end
	for _, name in ipairs(state.order) do M._action(name) end
	binds(opts.bind)
end

return M
