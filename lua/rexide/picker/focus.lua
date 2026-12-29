-- Moves the focus to a block, in the Rex session and in the user's app.

local M = {}

-- block(session, id, client) focuses the block with the given ID. It then asks
-- the app `client` to show the block's tab, because the Rex app doesn't always
-- follow when the session's active tab changes.
--
-- The app can refuse, for example if its Remote Control setting is off. The
-- block still has the focus in the session then, so errors are ignored.
function M.block(session, id, client)
	rex.call("session.focus_block", { session_id = session, block_id = id })
	local view = rex.call("session.view", { session_id = session })
	if not client or not view then return end
	rex.call("client.perform", {
		client_id = client, action = "session.select", timeout_ms = 1000,
		args = { session_id = session, window_id = view.active_window_id },
	})
end

return M
