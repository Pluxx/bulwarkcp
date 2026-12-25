-- Queries of the log check.
-- name: CreateLogCheck :one
INSERT INTO log_checks (at, planned, hours, days, truncated, verdict, rules, counts, ai_state, ai) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: GetLogCheck :one
SELECT * FROM log_checks WHERE id = ?;
-- name: LastLogCheck :one
SELECT * FROM log_checks ORDER BY id DESC LIMIT 1;
-- name: LastPlannedLogCheck :one
SELECT id FROM log_checks WHERE planned = 1 ORDER BY id DESC LIMIT 1;
-- name: WorstLogCheck :one
SELECT * FROM log_checks WHERE at >= ? ORDER BY CASE verdict WHEN 'critical' THEN 2 WHEN 'suspicious' THEN 1 ELSE 0 END DESC, id DESC LIMIT 1;
-- name: CountLogChecks :one
SELECT count(*) FROM log_checks WHERE at >= ?;
-- name: WaitingLogChecks :many
SELECT * FROM log_checks WHERE ai_state = 'waiting' AND at < ? ORDER BY id;
-- name: ListLogChecks :many
-- Checks that people start have a limit of their own, so that they can't push out the planned ones.
SELECT id, at, planned, hours, truncated, verdict, rules, ai_state FROM log_checks
WHERE id IN (SELECT p.id FROM log_checks p WHERE p.planned <> 0 ORDER BY p.id DESC LIMIT 125)
   OR id IN (SELECT m.id FROM log_checks m WHERE m.planned = 0 ORDER BY m.id DESC LIMIT 10)
ORDER BY id DESC;
-- name: SetLogCheckAI :exec
UPDATE log_checks SET verdict = ?, ai_state = ?, ai = ? WHERE id = ?;
-- name: CountLogChecksWithAI :one
SELECT count(*) FROM log_checks WHERE ai_state <> '' AND at >= sqlc.arg(since) AND at <= sqlc.arg(now);
-- name: DropOldLogCounts :exec
-- The numbers of all sites are only needed for the newest checks. Those that people start don't push out the planned ones,
-- and a weekly report still names what a planned one found.
UPDATE log_checks SET counts = '[]' WHERE log_checks.counts <> '[]' AND log_checks.planned = sqlc.arg(planned)
  AND (log_checks.planned = 0 OR log_checks.verdict = 'ok' OR log_checks.at < sqlc.arg(reported_after))
  AND log_checks.id NOT IN (SELECT l.id FROM log_checks l WHERE l.planned = sqlc.arg(planned) ORDER BY l.id DESC LIMIT sqlc.arg(keep));
-- name: DeleteOldLogChecks :exec
DELETE FROM log_checks WHERE log_checks.at < ? OR (log_checks.planned = 0 AND log_checks.id NOT IN (SELECT m.id FROM log_checks m WHERE m.planned = 0 ORDER BY m.id DESC LIMIT 100));
-- name: AddLogDaySum :exec
INSERT INTO log_days (day, site_id, what, value, hours) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (site_id, day, what) DO UPDATE SET value = value + excluded.value, hours = hours + excluded.hours;
-- name: AddLogDayPeak :exec
INSERT INTO log_days (day, site_id, what, value, hours) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (site_id, day, what) DO UPDATE SET value = max(value, excluded.value), hours = hours + excluded.hours;
-- name: LogDaysBefore :many
SELECT day, what, value, hours FROM log_days WHERE site_id = ? AND day < ?;
-- name: DeleteOldLogDays :exec
DELETE FROM log_days WHERE day < ? OR (site_id <> 0 AND site_id NOT IN (SELECT id FROM sites));

-- name: CountFailedSignIns :one
SELECT count(*) FROM audit WHERE at >= ? AND ok = 0 AND action IN ('Login', 'LoginTotp', 'LoginRecovery', 'LoginPasskeyFinish');
-- name: CountFailedJobs :one
SELECT count(*) FROM jobs WHERE state = 'failed' AND finished_at >= ?;
-- name: CountOpenAlerts :one
SELECT count(*) FROM alerts WHERE resolved_at = 0;
-- name: CountOpenJobsOfKind :one
SELECT count(*) FROM jobs WHERE kind = ? AND state IN ('queued', 'running');
