-- Queries of disk health.
-- name: ListDiskHealth :many
SELECT * FROM disk_health ORDER BY name LIMIT 100;
-- name: GetDiskHealth :one
SELECT * FROM disk_health WHERE name = ?;
-- name: SetDiskHealth :exec
INSERT INTO disk_health (name, report, checked_at) VALUES (?, ?, ?)
ON CONFLICT (name) DO UPDATE SET report = excluded.report, checked_at = excluded.checked_at;
-- name: DeleteDiskHealth :exec
DELETE FROM disk_health WHERE name = ?;
-- name: DeleteAllDiskHealth :exec
DELETE FROM disk_health;
-- name: ResolveDiskAlerts :many
UPDATE alerts SET resolved_at = ? WHERE key LIKE 'disk:%' AND resolved_at = 0 RETURNING *;
-- name: CountQueuedJobsOfKind :one
SELECT count(*) FROM jobs WHERE kind = ? AND state = 'queued';
