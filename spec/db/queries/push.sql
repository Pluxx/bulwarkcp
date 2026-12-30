-- name: SavePushSubscription :exec
INSERT OR REPLACE INTO push_subscriptions (session_id, browser, target_enc, text, done_text, failed_text, agents, alerts, jobs, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
-- name: DeletePushSubscription :exec
DELETE FROM push_subscriptions WHERE session_id = ?;
-- name: ForgetPushSubscription :exec
DELETE FROM push_subscriptions WHERE id = ?;
-- name: ListAdminPushSubscriptions :many
SELECT sqlc.embed(p), s.user_id FROM push_subscriptions p JOIN sessions s ON s.id = p.session_id JOIN users u ON u.id = s.user_id
WHERE s.state = 'full' AND u.disabled = 0 AND u.role IN ('owner', 'admin') ORDER BY p.id;
-- name: AlertsToPush :many
SELECT * FROM alerts WHERE push_at != 0 AND resolved_at = 0 ORDER BY id;
-- name: SetAlertPush :execrows
UPDATE alerts SET push_at = sqlc.arg(push_at) WHERE id = sqlc.arg(id) AND push_at = sqlc.arg(was);
-- name: JobsToPush :many
-- Only what somebody may have left alone: they see the end of a short job themselves.
SELECT * FROM jobs WHERE pushed = 0 AND user_id IS NOT NULL AND finished_at > sqlc.arg(after)
  AND (state = 'failed' OR (state = 'done' AND finished_at - started_at >= CAST(sqlc.arg(seconds) AS INTEGER))) ORDER BY id LIMIT 50;
-- name: SetJobPushed :execrows
UPDATE jobs SET pushed = 1 WHERE id = ? AND pushed = 0;
