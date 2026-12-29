-- Queries of the cron area.
-- name: ListCronJobs :many
SELECT * FROM cron_jobs WHERE site_id = ? ORDER BY id LIMIT 100;
-- name: GetCronJob :one
SELECT * FROM cron_jobs WHERE id = ? AND site_id = ?;
-- name: CreateCronJob :one
INSERT INTO cron_jobs (id, site_id, name, schedule, once_at, catch_up, command, timeout_s, enabled, created_at, alert) VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'cron_jobs'), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: UpdateCronJob :execrows
UPDATE cron_jobs SET name = ?, schedule = ?, once_at = ?, catch_up = ?, command = ?, timeout_s = ?, enabled = ?, alert = ? WHERE id = ? AND site_id = ?;
-- name: DeleteCronJob :exec
DELETE FROM cron_jobs WHERE id = ? AND site_id = ?;
-- name: OldOnceCron :many
SELECT c.id, c.site_id, s.name AS site FROM cron_jobs c JOIN sites s ON s.id = c.site_id
WHERE c.once_at > 0 AND c.once_at < sqlc.arg(before) AND s.state <> 'trashed' ORDER BY c.id LIMIT 50;
-- name: WatchedCron :many
-- Commands that can raise an alert. A suspended site runs none.
SELECT c.id, c.name, c.once_at, c.site_id, s.name AS site FROM cron_jobs c JOIN sites s ON s.id = c.site_id
WHERE c.alert != 0 AND c.enabled != 0 AND s.state IN ('active', 'failed') ORDER BY c.id LIMIT 2000;
