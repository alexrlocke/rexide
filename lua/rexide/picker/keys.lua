-- The keys that work inside the picker, using Rex's key names.
--
-- The defaults avoid two groups of keys that cause problems on a Mac. Alt
-- types symbols, and macOS uses ctrl+up and ctrl+down itself.

local M = {}

-- The default keys. The actions toggle_follow and toggle_maximize have no key
-- by default.
M.defaults = {
	["enter"] = "confirm",
	["shift+enter"] = "insert_plain",
	["esc"] = "cancel",
	["ctrl+c"] = "cancel",
	["down"] = "list_down",
	["up"] = "list_up",
	["ctrl+n"] = "list_down",
	["ctrl+p"] = "list_up",
	["ctrl+j"] = "list_down",
	["ctrl+k"] = "list_up",
	["ctrl+d"] = "list_scroll_down",
	["ctrl+u"] = "list_scroll_up",
	["pagedown"] = "list_scroll_down",
	["pageup"] = "list_scroll_up",
	["ctrl+home"] = "list_first",
	["ctrl+end"] = "list_last",
	["ctrl+f"] = "preview_scroll_down",
	["ctrl+b"] = "preview_scroll_up",
	["tab"] = "select_and_next",
	["shift+tab"] = "select_and_prev",
	["ctrl+a"] = "select_all",
	["ctrl+s"] = "open_split",
	["ctrl+v"] = "open_vsplit",
	["ctrl+t"] = "open_tab",
	["ctrl+q"] = "qflist",
	["ctrl+y"] = "cycle_target",
	["ctrl+g"] = "toggle_live",
	["ctrl+."] = "toggle_hidden",
	["ctrl+x"] = "toggle_ignored",
	["ctrl+r"] = "toggle_regex",
	["ctrl+o"] = "toggle_preview",
	["ctrl+l"] = "cycle_preview",
	["shift+up"] = "history_back",
	["shift+down"] = "history_forward",
	["ctrl+/"] = "help",
	["?"] = "help",
}

-- A description of each action, for the help window.
M.descriptions = {
	confirm = "act on the item (what the footer says)",
	insert_plain = "insert the plain path, whatever the app",
	cancel = "close",
	list_down = "move down", list_up = "move up",
	list_scroll_down = "move down a page", list_scroll_up = "move up a page",
	list_first = "first item", list_last = "last item",
	preview_scroll_down = "scroll the preview down", preview_scroll_up = "scroll the preview up",
	select_and_next = "select, and go to the next item", select_and_prev = "select, and go to the previous item",
	select_all = "select every match (again: none)",
	open = "open in the editor", open_split = "open in a split", open_vsplit = "open in a vertical split",
	open_tab = "open in a tab", qflist = "send every match to the quickfix list (or insert them)",
	cycle_target = "send files here, to an editor or to a coding agent",
	toggle_live = "live grep / filter the matches",
	toggle_hidden = "hidden files", toggle_ignored = "ignored files", toggle_follow = "follow links",
	toggle_regex = "regex / fixed text", toggle_preview = "show or hide the preview", toggle_maximize = "full window",
	history_back = "previous query", history_forward = "next query",
	cycle_preview = "move the preview: right, bottom, left, top",
	help = "these keys",
}

-- build(cfg) returns the default keys with the user's changes. cfg.keys maps a
-- key to the name of an action, or to false to remove the key.
function M.build(cfg)
	cfg = cfg or {}
	local out = {}
	for k, v in pairs(M.defaults) do out[k] = v end
	for k, v in pairs(cfg.keys or {}) do
		if v == false then out[k] = nil else out[k] = v end
	end
	return out
end

-- list(keys) returns the rows of the help window, sorted by action. Each row
-- is { key, action, description }.
function M.list(keys)
	local out = {}
	for k, a in pairs(keys) do
		out[#out + 1] = { k, a, M.descriptions[a] or a }
	end
	table.sort(out, function(x, y)
		if x[2] ~= y[2] then return x[2] < y[2] end
		return x[1] < y[1]
	end)
	return out
end

return M
