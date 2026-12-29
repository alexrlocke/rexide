-- App adapters decide what the picker's actions do in the app it was opened
-- over. They apply when no app is registered for the block. See deliver in
-- init.lua.
--
-- An adapter matches the process that runs in the block, and formats items for
-- it:
--
--   adapter = {
--     match = { argv0 = "claude" },      -- or a function(origin) that returns a bool
--     enter = { file = { insert = "@{relpath|cc} " }, ... },
--     chunk = 800,                       -- paste at most this many bytes at a time
--   }
--
-- Set editor = true for an editor, so that rexide never types into it. Also set
-- plugin = false if rexide has no plugin for that editor. The picker then tells
-- the user that it can't open files there.
--
-- Set agent = true for a coding agent. When the user picks over another app,
-- Ctrl+Y then offers to send the items to that agent.
--
-- An action looks up its entry by item kind. It uses enter[kind] if there is
-- one, and enter.any otherwise. Each entry has one sink, which says what to do
-- with the text: insert, submit, open, run or print. The join, prefix and
-- suffix fields control how several items are combined.
--
-- This module makes no calls to Rex, so it can be tested on its own.

local M = {}

local function basename(p)
	if type(p) ~= "string" then return p end
	return (p:gsub("/+$", ""):match("([^/]+)$")) or p
end
M.basename = basename

-- The built-in adapters, in the order they are checked. The user's adapters
-- are checked first.
M.builtins = {
	{ name = "claude", title = "Claude Code", agent = true,
		match = { any = { { argv0 = "claude" }, { invoked_path = "claude" } } },
		enter = {
			file = { insert = "@{relpath|cc} " },
			match = { insert = "@{loc|cc} " },
			range = { insert = "@{loc|cc} " },
			item = { insert = "{text} " },
		},
		chunk = 800,
	},
	{ name = "agent", agent = true,
		match = { name = { "codex", "gemini", "aider", "opencode", "amp", "cursor-agent", "crush", "goose", "qwen" } },
		enter = { file = { insert = "{relpath} " }, match = { insert = "{relpath}:{line} " }, range = { insert = "{relpath}:{line}-{end_line} " }, item = { insert = "{text} " } },
		chunk = 800,
	},
	{ name = "fish", match = { name = "fish" },
		enter = { file = { insert = "{relpath|fish} " }, match = { insert = "{relpath|fish} " }, range = { insert = "{relpath|fish} " }, item = { insert = "{text} " } } },
	{ name = "zsh", match = { name = "zsh" },
		enter = { file = { insert = "{relpath|sh} " }, match = { insert = "{relpath|sh} " }, range = { insert = "{relpath|sh} " }, item = { insert = "{text} " } } },
	{ name = "bash", match = { name = { "bash", "sh", "dash" } },
		enter = { file = { insert = "{relpath|sh} " }, match = { insert = "{relpath|sh} " }, range = { insert = "{relpath|sh} " }, item = { insert = "{text} " } } },
	{ name = "nvim", title = "Neovim", editor = true, match = { name = { "nvim", "neorex" } }, enter = { any = { open = true } } },
	{ name = "vim", title = "Vim", editor = true, match = { name = { "vim", "vi" } }, enter = { any = { open = true } } },
	-- Emacs has many names, such as emacs-30.1, emacs-nox and .emacs-wrapped.
	{ name = "emacs", title = "Emacs", editor = true, plugin = false,
		match = function(o) return o.name:lower():match("^%.?emacs") end,
		enter = { any = { open = true } } },
	{ name = "ssh", match = { name = { "ssh", "mosh-client", "et" } },
		enter = { file = { insert = "{relpath}" }, item = { insert = "{text}" } } },
	{ name = "tmux", match = { name = "tmux" },
		enter = { file = { insert = "{relpath}" }, item = { insert = "{text}" } } },
	{ name = "default", match = function() return true end,
		enter = { file = { insert = "{relpath}" }, match = { insert = "{relpath}:{line}" }, range = { insert = "{relpath}:{line}-{end_line}" }, item = { insert = "{text}" } } },
}

-- The fields of an origin that a match can test.
local fields = { "name", "argv0", "path", "invoked_path", "flavor", "title", "cwd" }

-- field returns a field of the origin in the form used for matching. It
-- removes the "-" that a login shell adds to argv0.
local function field(origin, k)
	local v = origin[k]
	if k == "argv0" and type(v) == "string" then v = v:gsub("^%-", "") end
	return v
end

local function one(want, got)
	if got == nil then return false end
	if type(want) == "table" then
		for _, w in ipairs(want) do
			if one(w, got) then return true end
		end
		return false
	end
	if want == got then return true end
	-- A path field also matches by its last element.
	if type(got) == "string" and got:find("/") then
		return basename(got) == want
	end
	-- A value that ends in "." matches as a prefix, such as "dev." for
	-- "dev.neorex".
	if type(got) == "string" and type(want) == "string" and want:sub(-1) == "." then
		return got:sub(1, #want) == want
	end
	return false
end

-- matches(m, origin) reports whether an adapter's match applies to an origin.
-- Every key must match. If a key has a list of values, any one of them may
-- match. If m has an any field, one of the tables in it must match.
function M.matches(m, origin)
	if m == nil then return false end
	if type(m) == "function" then
		local ok, r = pcall(m, origin)
		return ok and r and true or false
	end
	for k, want in pairs(m) do
		if k == "any" then
			local hit = false
			for _, sub in ipairs(want) do
				if M.matches(sub, origin) then hit = true break end
			end
			if not hit then return false end
		elseif not one(want, field(origin, k)) then
			return false
		end
	end
	return true
end

-- find(origin, user) returns the first adapter that matches. It checks the
-- user's adapters in the order they were added, then the built-in ones. A user
-- adapter that has the name of a built-in one, and no match of its own,
-- changes the built-in one.
function M.find(origin, user)
	local list = M.list(user)
	for _, p in ipairs(list) do
		if p.enabled ~= false and M.matches(p.match, origin) then return p end
	end
end

-- list(user) returns every adapter in the order they are checked. User
-- adapters that have the name of a built-in one are merged into it.
function M.list(user)
	user = user or {}
	local byname = {}
	for _, p in ipairs(user) do byname[p.name] = p end
	local out = {}
	local seen = {}
	for _, p in ipairs(user) do
		local base
		for _, b in ipairs(M.builtins) do
			if b.name == p.name then base = b end
		end
		if not base then out[#out + 1] = p end
	end
	for _, b in ipairs(M.builtins) do
		local u = byname[b.name]
		local p = b
		if u then
			p = {}
			for k, v in pairs(b) do p[k] = v end
			for k, v in pairs(u) do
				if k == "enter" and type(v) == "table" then
					local e = {}
					for kk, vv in pairs(b.enter or {}) do e[kk] = vv end
					for kk, vv in pairs(v) do e[kk] = vv end
					p.enter = e
				else
					p[k] = v
				end
			end
			-- An adapter with its own match is checked before the built-in
			-- ones.
			if u.match then
				table.insert(out, 1, p)
				seen[b.name] = true
			end
		end
		if not seen[b.name] then out[#out + 1] = p end
	end
	return out
end

-- sh quotes s for a POSIX shell.
local function sh(s)
	if s == "" then return "''" end
	if s:match("^[%w%./_%-+=:,@%%]+$") then return s end
	return "'" .. s:gsub("'", "'\\''") .. "'"
end
local function fish(s)
	if s == "" then return "''" end
	if s:match("^[%w%./_%-+=:,@%%]+$") then return s end
	return "'" .. s:gsub("\\", "\\\\"):gsub("'", "\\'") .. "'"
end
local function uri(s)
	return "file://" .. s:gsub("[^%w%-%._~/]", function(c) return string.format("%%%02X", string.byte(c)) end)
end
-- cc quotes a path for Claude Code. A path with spaces goes in double quotes,
-- with any line suffix inside them.
local function cc(s)
	if s:find("[%s\"]") then return '"' .. s:gsub('"', '\\"') .. '"' end
	return s
end
local function q(s)
	if s:find("%s") then return '"' .. s:gsub('"', '\\"') .. '"' end
	return s
end

M.filters = {
	sh = sh, fish = fish, uri = uri, cc = cc, q = q,
	name = basename,
	dir = function(s) return (s:match("^(.*)/[^/]*$")) or "." end,
	upper = string.upper, lower = string.lower,
}

-- rel returns abs relative to dir, or abs itself if it is too far from dir.
local function rel(abs, dir)
	if not abs or abs == "" then return "" end
	if not dir or dir == "" then return abs end
	dir = dir:gsub("/+$", "")
	if abs == dir then return "." end
	if abs:sub(1, #dir + 1) == dir .. "/" then return abs:sub(#dir + 2) end
	-- Go up at most three levels.
	local up, d = "", dir
	for _ = 1, 3 do
		d = d:match("^(.*)/[^/]+$")
		if not d or d == "" then break end
		up = up .. "../"
		if abs:sub(1, #d + 1) == d .. "/" then return up .. abs:sub(#d + 2) end
	end
	return abs
end

-- vars(item, origin) returns the template fields of an item.
function M.vars(item, origin)
	local abs = item.abspath or item.path or ""
	local v = {
		path = item.path or "",
		abspath = abs,
		relpath = rel(abs, origin and origin.cwd),
		name = basename(abs ~= "" and abs or (item.text or "")),
		line = item.line and item.line > 0 and tostring(item.line) or "",
		end_line = item.end_line and item.end_line > 0 and tostring(item.end_line) or "",
		col = item.col and item.col > 0 and tostring(item.col) or "",
		text = item.text or "",
		kind = item.kind or "",
	}
	-- loc is the path with "#L5" for a line, or "#L5-9" for a range. GitHub
	-- and Claude Code use the same form.
	local loc = v.relpath
	if v.line ~= "" then
		loc = loc .. "#L" .. v.line
		if v.end_line ~= "" and v.end_line ~= v.line then loc = loc .. "-" .. v.end_line end
	end
	v.loc = loc
	return v
end

-- render(template, item, origin) fills in the {field|filter|...} parts of a
-- template. The template may also be a function(item, origin) that returns
-- text.
function M.render(t, item, origin)
	if type(t) == "function" then return tostring(t(item, origin) or "") end
	local vars = M.vars(item, origin)
	return (tostring(t):gsub("{([%w_]+)([^}]*)}", function(name, rest)
		local v = vars[name]
		if v == nil then return "{" .. name .. rest .. "}" end
		for f in rest:gmatch("|([%w_]+)") do
			if f == "abs" then
				v = vars.abspath
			elseif M.filters[f] then
				v = M.filters[f](v)
			end
		end
		return v
	end))
end

-- editor_command(template, items) returns the command that opens items in a new
-- editor. The template is a list of arguments, which are filled in from the
-- first item. An argument is left out if the item has no value for one of its
-- fields, such as {line}. The paths of the other items follow {path}, without
-- duplicates.
function M.editor_command(template, items)
	local first = setmetatable({ path = items[1].abspath }, { __index = items[1] })
	local vars, seen, out = M.vars(first), {}, {}
	for _, arg in ipairs(template) do
		local missing = false
		for name in arg:gmatch("{([%w_]+)") do missing = missing or vars[name] == "" end
		if not missing then out[#out + 1] = M.render(arg, first) end
		if arg:find("{path", 1, true) then
			seen[first.path] = true
			for _, it in ipairs(items) do
				if not seen[it.abspath] then out[#out + 1] = it.abspath end
				seen[it.abspath] = true
			end
		end
	end
	return out
end

local sinks = { "insert", "submit", "open", "run", "print" }

-- entry(adapter, kind) returns the adapter's entry for a kind of item. If it
-- has none, entry returns the one from the default adapter.
function M.entry(p, kind)
	local e = p and p.enter or {}
	local found = e[kind] or e.any
	if found then return found end
	for _, b in ipairs(M.builtins) do
		if b.name == "default" then return b.enter[kind] or b.enter.item end
	end
end

-- sink(entry) returns the name and the value of the entry's sink.
function M.sink(entry)
	for _, s in ipairs(sinks) do
		if entry[s] ~= nil and entry[s] ~= false then return s, entry[s] end
	end
end

-- text(entry, value, items, origin) renders the items as text. It joins them
-- with entry.join, or a space by default, and adds the entry's prefix and
-- suffix.
function M.text(entry, value, items, origin)
	local parts = {}
	for i, it in ipairs(items) do parts[i] = M.render(value, it, origin) end
	local join = entry.join
	if join == nil then
		-- Items that end with a space need no separator.
		join = (parts[1] or ""):match("%s$") and "" or " "
	end
	return (entry.prefix or "") .. table.concat(parts, join) .. (entry.suffix or "")
end

-- chunks(s, n) splits s into pieces of at most n bytes, without splitting a
-- UTF-8 character.
function M.chunks(s, n)
	if not n or n <= 0 or #s <= n then return { s } end
	local out, i = {}, 1
	while i <= #s do
		local j = math.min(i + n - 1, #s)
		-- Move back to the start of a character.
		while j < #s and j > i do
			local b = s:byte(j + 1)
			if b < 0x80 or b >= 0xC0 then break end
			j = j - 1
		end
		out[#out + 1] = s:sub(i, j)
		i = j + 1
	end
	return out
end

-- describe(adapter, kind) returns a short hint that says what Enter does, such
-- as "@path → claude".
function M.describe(p, kind)
	local e = M.entry(p, kind or "file")
	if not e then return "" end
	local s, v = M.sink(e)
	local who = p and (p.title or p.name) or "?"
	if s == "open" then
		if p and p.plugin == false then return "nothing: no plugin for " .. who end
		return "open → " .. who
	end
	if s == "run" then return "run → " .. who end
	if s == "print" then return "print" end
	if type(v) == "function" then return s .. " → " .. who end
	local sample = M.render(v, { path = "path", abspath = "path", text = "text", line = 1, end_line = kind == "range" and 2 or nil, kind = kind }, { cwd = "" })
	sample = sample:gsub("%s+$", "")
	if s == "submit" then sample = sample .. " ⏎" end
	return sample .. " → " .. who
end

return M
