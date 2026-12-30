-- Tests the Neovim plugin against a real rexide server:
--
--   REXIDE_BIN=./rexide nvim --headless -u NONE -l test/nvim/adapter_spec.lua
vim.opt.rtp:prepend("nvim")
package.path = "nvim/lua/?.lua;nvim/lua/?/init.lua;" .. package.path
local bin = assert(os.getenv("REXIDE_BIN"), "set REXIDE_BIN to a rexide binary")
-- The directory is in /tmp because $TMPDIR is too long for a socket path on
-- macOS.
local dir = "/tmp/rxn" .. vim.uv.os_getpid()
vim.fn.mkdir(dir .. "/work/sub", "p")
vim.fn.writefile({ "one", "two", "three" }, dir .. "/work/a.txt")
vim.fn.writefile({ "x" }, dir .. "/work/sub/b.txt")

local function serve()
	return vim.fn.jobstart({ bin, "serve", "--dir", dir .. "/run", "--state", dir .. "/state", "--idle", "-1s" })
end
local srv = serve()
local sock = dir .. "/run/rexide.sock"
assert(vim.wait(5000, function() return vim.uv.fs_stat(sock) ~= nil end, 10), "the server never made its socket")

local failed, passed = 0, 0
local function test(name, fn)
	local ok, err = xpcall(fn, debug.traceback)
	if ok then
		passed = passed + 1
		-- Print each test as it finishes, so that a log shows where a run hung.
		io.stderr:write("ok " .. name .. "\n")
	else
		failed = failed + 1
		io.stderr:write("FAIL " .. name .. "\n" .. tostring(err) .. "\n\n")
	end
end
local function eq(want, got, what)
	if vim.inspect(want) ~= vim.inspect(got) then
		error(("%s: want %s, got %s"):format(what or "value", vim.inspect(want), vim.inspect(got)), 2)
	end
end
-- sync calls the server and waits for its answer.
local rexide = require("rexide")
local function sync(method, params)
	local done, res, err = false
	rexide.call(method, params, function(r, e) done, res, err = true, r, e end)
	assert(vim.wait(5000, function() return done end, 5), method .. " never answered")
	return res, err
end
local pid = vim.uv.os_getpid()
local function registered()
	return vim.wait(2000, function()
		local r = sync("receiver.find", { pids = { pid } })
		return type(r) == "table" and r.kind == "nvim"
	end, 20)
end

rexide.setup({ socket = sock, block = "block:test" })
assert(vim.wait(5000, function() return rexide._state.pipe ~= nil end, 10), "never connected")
assert(registered(), "the server never registered this Neovim")

test("it registers its block, name, verbs, kinds and sources", function()
	local r = sync("receiver.find", { block = "block:test" })
	eq("nvim", type(r) == "table" and r.kind, "kind")
	eq("Neovim", r.name, "name")
	eq(rexide.VERBS, r.verbs, "verbs")
	eq(rexide.KINDS, r.kinds, "kinds")
	eq({ "buffers" }, r.sources, "sources")
end)

test("receiver.deliver opens items at their line", function()
	local cases = {
		{ name = "edit at a line", verb = "edit", items = { { abspath = dir .. "/work/a.txt", line = 2, col = 1 } }, file = "a.txt", line = 2, wins = 1 },
		{ name = "vsplit", verb = "vsplit", items = { { abspath = dir .. "/work/sub/b.txt" } }, file = "b.txt", line = 1, wins = 2 },
		{ name = "split", verb = "split", items = { { abspath = dir .. "/work/a.txt", line = 3 } }, file = "a.txt", line = 3, wins = 3 },
		{ name = "a tab", verb = "tab", items = { { abspath = dir .. "/work/a.txt", line = 3 } }, file = "a.txt", line = 3, wins = 1 },
		{ name = "a path with no abspath", verb = "edit", items = { { path = dir .. "/work/sub/b.txt" } }, file = "b.txt", line = 1, wins = 1 },
		{ name = "a path relative to the root", verb = "edit", root = dir .. "/work", items = { { path = "a.txt", line = 2 } }, file = "a.txt", line = 2, wins = 1 },
	}
	for _, c in ipairs(cases) do
		local r, err = sync("receiver.deliver", { block = "block:test", pids = { pid }, verb = c.verb, kind = "file", items = c.items, root = c.root })
		eq(true, r and r.delivered, c.name .. ": delivered (" .. tostring(err) .. ")")
		eq(c.file, vim.fn.expand("%:t"), c.name .. ": file")
		eq(1, vim.fn.filereadable(vim.fn.expand("%:p")), c.name .. ": the file is there")
		eq(c.line, vim.api.nvim_win_get_cursor(0)[1], c.name .. ": line")
		eq(c.wins, #vim.api.nvim_tabpage_list_wins(0), c.name .. ": windows")
	end
end)

test("without a block, it opens in the current window, and says where that is", function()
	local id = sync("receiver.find", { block = "block:test" }).id
	local r, err = sync("receiver.deliver", { id = id, verb = "edit", kind = "file", items = { { abspath = dir .. "/work/a.txt", line = 2 } } })
	eq(true, r and r.delivered, "delivered (" .. tostring(err) .. ")")
	eq("block:test", r.block, "block")
	eq("a.txt", vim.fn.expand("%:t"), "file")
end)

test("it tells the server its current file", function()
	local function file()
		return vim.wait(2000, function()
			local r = sync("receiver.find", { block = "block:test" })
			return r.file == vim.api.nvim_buf_get_name(0)
		end, 10)
	end
	vim.cmd("edit " .. vim.fn.fnameescape(dir .. "/work/sub/b.txt"))
	eq(true, file(), "after :edit")
	vim.cmd("edit " .. vim.fn.fnameescape(dir .. "/work/a.txt"))
	eq(true, file(), "after another")
end)

test("receiver.deliver qflist fills the quickfix list", function()
	sync("receiver.deliver", { pids = { pid }, verb = "qflist", kind = "match", items = {
		{ abspath = dir .. "/work/a.txt", line = 1, text = "one" },
		{ abspath = dir .. "/work/a.txt", line = 3, text = "three" },
	} })
	local qf = vim.fn.getqflist()
	eq(2, #qf, "entries")
	eq(3, qf[2].lnum, "second line")
	vim.cmd("cclose")
end)

test("plain items aren't delivered to it", function()
	local r = sync("receiver.deliver", { block = "block:test", verb = "edit", kind = "item", items = { { text = "staging" } } })
	eq(false, r and r.delivered, "delivered")
end)

test("the buffers picker lists this Neovim's buffers, the current first", function()
	vim.cmd("edit " .. vim.fn.fnameescape(dir .. "/work/sub/b.txt"))
	local o = sync("picker.open", { spec = { source = "buffers", name = "buffers" }, origin = { block = "block:test", pids = { pid }, cwd = dir .. "/work" } })
	assert(o and o.id, "picker.open: " .. vim.inspect(o))
	eq("Neovim", o.receiver and o.receiver.name, "the footer's receiver")
	local p
	assert(vim.wait(2000, function()
		p = sync("picker.query", { id = o.id, query = "", limit = 10, width = 80 })
		return p and not p.loading
	end, 20))
	local texts = {}
	for _, r in ipairs(p.rows or {}) do
		local t = {}
		for _, s in ipairs(r.s) do t[#t + 1] = s.t end
		texts[#texts + 1] = table.concat(t)
	end
	eq(true, texts[1] ~= nil and texts[1]:find("b.txt", 1, true) ~= nil, "current buffer first: " .. vim.inspect(texts))
	eq(true, #texts >= 2, "both buffers: " .. vim.inspect(texts))
end)

test("it finds the server again after a restart", function()
	vim.fn.jobstop(srv)
	vim.fn.jobwait({ srv }, 3000)
	assert(vim.wait(3000, function() return rexide._state.pipe == nil end, 10), "never saw the hang-up")
	vim.fn.delete(sock)
	srv = serve()
	-- Connect now instead of waiting 5 seconds for the first retry.
	assert(vim.wait(5000, function() return vim.uv.fs_stat(sock) ~= nil end, 10))
	rexide.connect()
	assert(vim.wait(3000, function() return rexide._state.pipe ~= nil end, 10), "never reconnected")
	assert(registered(), "not registered after reconnecting")
end)

rexide.disconnect()

-- Tests inside neorex. Two windows stand in for its panes, and publish stands
-- in for neorex itself.

vim.cmd("silent! tabonly | silent! only")
local left = vim.api.nvim_get_current_win()
vim.cmd("vsplit")
local right = vim.api.nvim_get_current_win()
local a, b = dir .. "/work/a.txt", dir .. "/work/sub/b.txt"

local function publish(panes)
	vim.g.neorex_panes = panes
	vim.api.nvim_exec_autocmds("User", { pattern = "NeorexPanesChanged", modeline = false })
end
-- find waits until the receiver registered for block passes check, and returns
-- it. It has to poll, because the plugin may not have registered yet.
local function find(block, check)
	local r
	assert(vim.wait(3000, function()
		r = sync("receiver.find", { block = block, pids = { 1 } }) -- the pane runs neorex's helper
		return check(r)
	end, 10), block .. ": last found " .. vim.inspect(r))
	return r
end
local function registered_here(r) return type(r) == "table" end

vim.g.neorex = true
rexide.setup({ socket = sock })
assert(vim.wait(5000, function() return rexide._state.pipe ~= nil end, 10), "never connected")

test("neorex: it registers every pane, once they come, with no pids", function()
	publish({ { block = "block:left", win = left }, { block = "block:right", win = right } })
	local r = find("block:right", registered_here)
	eq("neorex", r.kind, "kind")
	eq({ "block:left", "block:right" }, r.blocks, "blocks")
	eq(nil, r.pids, "pids")
end)

test("neorex: a :cd registers again, with the new cwd", function()
	local work = vim.uv.fs_realpath(dir .. "/work")
	vim.cmd("cd " .. vim.fn.fnameescape(work))
	find("block:left", function(r) return r.cwd == work end)
end)

test("neorex: receiver.deliver opens in the block's window", function()
	local cases = {
		{ name = "the second pane", block = "block:right", verb = "edit", file = a, win = right },
		{ name = "the first", block = "block:left", verb = "edit", file = b, win = left },
		{ name = "a split of the second", block = "block:right", verb = "split", file = b, from = right },
	}
	for _, c in ipairs(cases) do
		sync("receiver.deliver", { block = c.block, verb = c.verb, kind = "file", items = { { abspath = c.file } } })
		eq(vim.fs.basename(c.file), vim.fn.expand("%:t"), c.name .. ": file")
		-- A split opens a new window, so check the window that it came from.
		local win = c.from and vim.fn.win_getid(vim.fn.winnr("#")) or vim.api.nvim_get_current_win()
		eq(c.win or c.from, win, c.name .. ": window")
	end
end)

test("neorex: over a pane whose window is gone, it opens in the current one", function()
	local gone = vim.api.nvim_get_current_win() -- the split above
	publish({ { block = "block:left", win = left }, { block = "block:right", win = right }, { block = "block:gone", win = gone } })
	find("block:gone", registered_here)
	vim.api.nvim_win_close(gone, true)
	vim.api.nvim_set_current_win(right)
	local r = sync("receiver.deliver", { block = "block:gone", verb = "edit", kind = "file", items = { { abspath = a } } })
	eq(true, r and r.delivered, "delivered")
	eq(right, vim.api.nvim_get_current_win(), "window")
end)

test("neorex: it answers with the pane of a new split, once neorex has made it", function()
	local id = find("block:left", registered_here).id
	-- neorex publishes the new window's pane a little later.
	vim.api.nvim_create_autocmd("WinNew", { once = true, callback = function()
		vim.defer_fn(function()
			publish({ { block = "block:left", win = left }, { block = "block:right", win = right }, { block = "block:new", win = vim.api.nvim_get_current_win() } })
		end, 50)
	end })
	local r = sync("receiver.deliver", { id = id, verb = "vsplit", kind = "file", items = { { abspath = b } } })
	eq("block:new", r and r.block, "block")
	vim.api.nvim_win_close(0, true)
end)

test("neorex: with the last pane gone, it takes nothing", function()
	publish({})
	find("block:left", function(r) return not registered_here(r) end)
end)

rexide.disconnect()
vim.fn.jobstop(srv)
vim.fn.jobwait({ srv }, 3000)

-- Tests of the connection. A fake server in this Neovim counts connections. It
-- can also send requests that the real server would refuse.

local fake = { accepted = 0, open = 0, sock = dir .. "/fake.sock", srv = vim.uv.new_pipe(false) }
assert(fake.srv:bind(fake.sock))
fake.srv:listen(8, function()
	local c = vim.uv.new_pipe(false)
	fake.srv:accept(c)
	fake.accepted, fake.open, fake.client, fake.said = fake.accepted + 1, fake.open + 1, c, ""
	c:read_start(function(err, data)
		if err or not data then
			fake.open = fake.open - 1
			c:close()
			return
		end
		fake.said = fake.said .. data
	end)
end)
-- ask calls the plugin as the server would, and waits for its answer. It skips
-- the plugin's own calls, which register it again.
local function ask(method, params)
	fake.said = ""
	fake.client:write(vim.json.encode({ v = 1, id = 1, method = method, params = params }) .. "\n")
	local answer
	assert(vim.wait(3000, function()
		for line in fake.said:gmatch("([^\n]*)\n") do
			local m = vim.json.decode(line)
			if not m.method then answer = m end
		end
		return answer
	end, 5), method .. " never answered")
	return answer
end

test("two calls close together share one connection", function()
	rexide.setup({ socket = fake.sock })
	rexide.connect()
	assert(vim.wait(3000, function() return rexide._state.pipe ~= nil end, 5), "never connected")
	vim.wait(100)
	eq(1, fake.accepted, "connections")
	rexide.disconnect()
end)

test("disconnecting while it connects leaves no connection behind", function()
	rexide.setup({ socket = fake.sock })
	rexide.disconnect()
	vim.wait(200)
	eq(nil, rexide._state.pipe, "connected")
	eq(0, fake.open, "connections open")
end)

rexide.setup({ socket = fake.sock })
-- Wait for the registration, so that the next message is the answer to ask.
assert(vim.wait(3000, function() return fake.open == 1 and fake.said:find("\n", 1, true) end, 5), "never registered")

test("receiver.deliver: a verb it doesn't take is an error", function()
	local r = ask("receiver.deliver", { block = "block:left", verb = "nope", items = {}, root = "" })
	eq("internal", r.error and r.error.code)
end)

test("neorex: buffers puts the block's own first, at its window's line", function()
	vim.g.neorex_panes = { { block = "block:left", win = left }, { block = "block:right", win = right } }
	vim.api.nvim_win_set_cursor(right, { 3, 0 }) -- a.txt, from above
	vim.api.nvim_set_current_win(left) -- b.txt
	for block, want in pairs({ ["block:left"] = { "b.txt", 1 }, ["block:right"] = { "a.txt", 3 } }) do
		local first = ask("source.list", { name = "buffers", block = block }).result.items[1]
		eq(want, { first.name, first.line }, block)
	end
end)

test("receiver.deliver: a relative path with no root", function()
	vim.cmd("cd " .. vim.fn.fnameescape(dir .. "/work"))
	local r = ask("receiver.deliver", { verb = "edit", items = { { path = "a.txt" } } })
	eq(nil, r.error, "error")
	eq("a.txt", vim.fn.expand("%:t"), "file")
end)

test("receiver.deliver: a call that has expired does nothing", function()
	vim.cmd("edit " .. vim.fn.fnameescape(b))
	local r = ask("receiver.deliver", { verb = "edit", items = { { abspath = a } }, expires = (os.time() - 5) * 1000 })
	eq("internal", r.error and r.error.code)
	eq("b.txt", vim.fn.expand("%:t"), "file")
end)

test("neorex: one that never publishes its panes is too old, and says so", function()
	local said = 0
	vim.notify_once = function() said = said + 1 end
	rexide._panes_wait = 20
	for _, panes in ipairs({ false, {} }) do
		vim.g.neorex_panes = panes or nil
		rexide.setup({ socket = fake.sock })
		vim.wait(100)
	end
	eq(1, said, "messages")
end)

rexide.disconnect()
fake.srv:close()
vim.fn.delete(dir, "rf")
io.stderr:write(("%d passed, %d failed\n"):format(passed, failed))
vim.cmd(failed > 0 and "cquit 1" or "qall!")
