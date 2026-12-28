-- A connection from Rex's Lua code to the rexide server. The picker block and
-- the config both use it.
--
-- Lua cannot open sockets. Instead, "rexide channel" asks the server for a
-- pair of FIFOs. Calls go through one and answers come back through the other,
-- as one JSON object per line. Only one call runs at a time.
--
-- If the server is not running, the channel starts it with the action
-- rexide_picker_start and tries again. The action is needed because a block's
-- own commands end with the block. If the server has a different version from
-- this module, the channel replaces it.

local M = {}

local Channel = {}
Channel.__index = Channel

local function decode(s)
	local ok, v = pcall(rex.json.decode, s)
	if ok then return v end
end

-- open runs "rexide channel" and opens the two FIFOs that it returns.
local function open(bin, name)
	local r = rex.exec({ bin, "channel", name })
	local p = r and r.ok and decode(r.stdout or "")
	if type(p) ~= "table" or not p.req then
		local err = (r and r.stderr or ""):gsub("%s+$", "")
		return nil, err ~= "" and err or "no answer from " .. bin
	end
	local w, werr = io.open(p.req, "w")
	if not w then return nil, "open " .. p.req .. ": " .. tostring(werr) end
	w:setvbuf("no")
	local rd, rerr = io.open(p.rsp, "r")
	if not rd then
		w:close()
		return nil, "open " .. p.rsp .. ": " .. tostring(rerr)
	end
	return { w = w, r = rd, version = p.version }
end

-- connect(opts) returns a channel. The options are:
--
--   bin       the rexide binary
--   version   the version that the server should have
--   start     a function(replace) that starts the server. If nil, connect does not
--             start one.
--   name      a name for the server's log
function M.connect(opts)
	local self = setmetatable({ opts = opts, next_id = 0 }, Channel)
	local ok, err = self:reconnect()
	if not ok then return nil, err end
	return self
end

function Channel:reconnect()
	self:close()
	local o = self.opts
	local c, err = open(o.bin, o.name or "lua")
	if not c and o.start then
		o.start(false)
		-- A new server needs a few milliseconds before it accepts connections.
		for _ = 1, 150 do
			rex.sleep(0.01)
			c, err = open(o.bin, o.name or "lua")
			if c then break end
		end
	end
	if not c then return false, err end
	if o.version and c.version ~= o.version and o.start then
		-- The server is from another build, so replace it.
		local old = c.version
		pcall(c.w.close, c.w)
		pcall(c.r.close, c.r)
		o.start(true)
		c = nil
		for _ = 1, 150 do
			rex.sleep(0.01)
			local n = open(o.bin, o.name or "lua")
			if n and n.version == o.version then c = n break end
			if n then pcall(n.w.close, n.w) pcall(n.r.close, n.r) end
		end
		if not c then return false, "the rexide server is version " .. tostring(old) .. ", not " .. o.version .. ", and didn't restart" end
	end
	self.w, self.r, self.version = c.w, c.r, c.version
	return true
end

function Channel:close()
	if self.w then pcall(self.w.close, self.w) end
	if self.r then pcall(self.r.close, self.r) end
	self.w, self.r = nil, nil
end

local function once(self, method, params)
	if not self.w then return nil, "closed" end
	self.next_id = self.next_id + 1
	local id = self.next_id
	local line = rex.json.encode({ v = 1, id = id, method = method, params = params or {} })
	local ok = pcall(self.w.write, self.w, line .. "\n")
	if not ok then return nil, "closed" end
	while true do
		local resp = self.r:read("*l")
		if not resp then return nil, "closed" end
		local m = decode(resp)
		if type(m) == "table" and m.id == id then
			if m.error and m.error ~= rex.json.null then
				return nil, (m.error.code or "error") .. ": " .. (m.error.message or ""), m.error.code
			end
			if m.result == rex.json.null then return nil end
			return m.result
		end
		-- Skip notices, and answers to calls that have timed out.
	end
end

-- call(method, params) returns the result, or nil and an error. If the server
-- has gone away, it connects again and retries once.
function Channel:call(method, params)
	local res, err, code = once(self, method, params)
	if err == "closed" then
		local ok, cerr = self:reconnect()
		if not ok then return nil, cerr end
		res, err, code = once(self, method, params)
	end
	return res, err, code
end

return M
