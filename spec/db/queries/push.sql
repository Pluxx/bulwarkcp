-- name: SavePushSubscription :exec
INSERT OR REPLACE INTO push_subscriptions (session_id, browser, target_enc, text, created_at) VALUES (?, ?, ?, ?, ?);
-- name: DeletePushSubscription :exec
DELETE FROM push_subscriptions WHERE session_id = ?;
-- name: ForgetPushSubscription :exec
DELETE FROM push_subscriptions WHERE id = ?;
-- name: ListAdminPushSubscriptions :many
SELECT p.* FROM push_subscriptions p JOIN sessions s ON s.id = p.session_id JOIN users u ON u.id = s.user_id
WHERE s.state = 'full' AND u.disabled = 0 AND u.role IN ('owner', 'admin') ORDER BY p.id;
