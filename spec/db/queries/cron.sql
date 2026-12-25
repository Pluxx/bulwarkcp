-- Queries of the cron area.
-- name: ListCronJobs :many
SELECT * FROM cron_jobs WHERE site_id = ? ORDER BY id LIMIT 100;
-- name: GetCronJob :one
SELECT * FROM cron_jobs WHERE id = ? AND site_id = ?;
-- name: CreateCronJob :one
INSERT INTO cron_jobs (site_id, name, schedule, command, timeout_s, enabled, created_at) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: UpdateCronJob :execrows
UPDATE cron_jobs SET name = ?, schedule = ?, command = ?, timeout_s = ?, enabled = ? WHERE id = ? AND site_id = ?;
-- name: DeleteCronJob :exec
DELETE FROM cron_jobs WHERE id = ? AND site_id = ?;
