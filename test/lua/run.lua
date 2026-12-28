-- Runs the Lua tests. Run it from the root of the repository:
--
--   nvim --headless -l test/lua/run.lua [filter]
--
-- Rex runs Lua 5.1 with a utf8 library, and Neovim's LuaJIT is compatible with
-- 5.1. This means that the modules that make no calls to Rex can run here
-- unchanged.
package.path = "lua/?.lua;lua/?/init.lua;test/lua/?.lua;" .. package.path
local filter = arg[1]
local failed, passed = 0, 0
_G.test = function(name, fn)
	if filter and not name:find(filter, 1, true) then return end
	local ok, err = xpcall(fn, debug.traceback)
	if ok then
		passed = passed + 1
	else
		failed = failed + 1
		io.stderr:write("FAIL " .. name .. "\n" .. tostring(err) .. "\n\n")
	end
end
local function show(v, ind)
	ind = ind or ""
	if type(v) ~= "table" then return type(v) == "string" and string.format("%q", v) or tostring(v) end
	local keys = {}
	for k in pairs(v) do keys[#keys + 1] = k end
	table.sort(keys, function(a, b) return tostring(a) < tostring(b) end)
	local parts = {}
	for _, k in ipairs(keys) do parts[#parts + 1] = ind .. "  " .. tostring(k) .. " = " .. show(v[k], ind .. "  ") end
	return "{\n" .. table.concat(parts, ",\n") .. "\n" .. ind .. "}"
end
_G.show = show
_G.eq = function(want, got, what)
	if show(want) ~= show(got) then
		error((what and (what .. ": ") or "") .. "got " .. show(got) .. "\nwant " .. show(want), 2)
	end
end
for _, f in ipairs(vim.fn.glob("test/lua/*_spec.lua", false, true)) do dofile(f) end
print(("%d passed, %d failed"):format(passed, failed))
if failed > 0 then os.exit(1) end
