-- A small fuzzy filter for short lists, such as menus. It runs inside the
-- block, so these lists need no server.
--
-- It supports smart case and several terms separated by spaces. Each term
-- matches as a subsequence. The scoring uses a few of fzf's bonuses, so that
-- short lists rank in a similar way to long ones. It works on bytes instead of
-- characters.

local M = {}

local function is_word(c)
	return c and c:match("[%w]") ~= nil
end

-- term scores one search term against text. Both must already have the right
-- case. It returns the best score and the positions of the matched bytes, or
-- nil.
local function term(t, text)
	local best, best_pos
	local first = t:sub(1, 1)
	local start = 1
	while true do
		local s = text:find(first, start, true)
		if not s then break end
		local pos, score, i, prev = { s }, 0, 2, s
		local ok = true
		for j = 2, #t do
			local p = text:find(t:sub(j, j), prev + 1, true)
			if not p then ok = false break end
			pos[#pos + 1] = p
			prev = p
			i = i + 1
		end
		if not ok then break end
		for k, p in ipairs(pos) do
			score = score + 16
			local before = p > 1 and text:sub(p - 1, p - 1) or nil
			if not is_word(before) then score = score + (k == 1 and 16 or 8) end
			if k > 1 and pos[k - 1] == p - 1 then score = score + 6 end
		end
		-- Gaps lower the score slightly.
		score = score - (pos[#pos] - pos[1] - #pos + 1)
		if s == 1 then score = score + 8 end
		if not best or score > best then best, best_pos = score, pos end
		start = s + 1
	end
	return best, best_pos
end

-- filter(texts, query) returns the matching texts, best first. Each result is
-- { index, score, positions }.
function M.filter(texts, query)
	local terms = {}
	for w in query:gmatch("%S+") do terms[#terms + 1] = w end
	local out = {}
	if #terms == 0 then
		for i = 1, #texts do out[i] = { i, 0, {} } end
		return out
	end
	for i, text in ipairs(texts) do
		local total, all = 0, {}
		local ok = true
		for _, t in ipairs(terms) do
			local cased = text
			if t == t:lower() then cased = text:lower() end
			local s, pos = term(t, cased)
			if not s then ok = false break end
			total = total + s
			for _, p in ipairs(pos) do all[#all + 1] = p end
		end
		if ok then
			table.sort(all)
			out[#out + 1] = { i, total, all }
		end
	end
	table.sort(out, function(a, b)
		if a[2] ~= b[2] then return a[2] > b[2] end
		if #texts[a[1]] ~= #texts[b[1]] then return #texts[a[1]] < #texts[b[1]] end
		return a[1] < b[1]
	end)
	return out
end

return M
