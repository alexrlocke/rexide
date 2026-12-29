-- The connection to the rexide server, and the log. The picker block and the
-- preview block run in the same process, so they share both.

local channel = require("rexide.picker.channel")

local M = {}

-- log(...) writes its arguments to the log of the Rex server.
function M.log(...)
	local t = {}
	for i = 1, select("#", ...) do t[#t + 1] = tostring(select(i, ...)) end
	io.stderr:write("rexide: " .. table.concat(t, " ") .. "\n")
end

local debug_on = false

-- check_debug() turns the debug log on if the file $REXIDE_DIR/debug exists.
-- Call it when a block is created, because a block can't read files while it
-- draws.
function M.check_debug()
	local dir = os.getenv("REXIDE_DIR") or ((os.getenv("XDG_RUNTIME_DIR") or "/tmp") .. "/rexide")
	debug_on = rex.fs.exists(dir .. "/debug")
end

-- debug_log(...) is like log, but writes only if the debug log is on.
function M.debug_log(...)
	if debug_on then M.log(...) end
end

local ch

-- call(method, params) calls a method of the server and returns its result. It
-- returns nil and an error if the call fails. The first call connects to the
-- server, and starts it if needed.
--
-- The whole process waits for the answer, so calls from the two blocks can't
-- overlap.
function M.call(method, params)
	if not ch then
		local c, err = channel.connect({
			bin = rex.settings.bin, version = rex.settings.version, name = "picker",
			start = function(replace) rex.invoke("rexide_picker_start", { replace = replace }) end,
		})
		if not c then return nil, err end
		ch = c
	end
	return ch:call(method, params)
end

return M
