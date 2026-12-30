-- Queries of the workspaces of coding agents.
-- name: CreateWorkspace :one
INSERT INTO coding_workspaces (name, created_at) VALUES (?, ?) RETURNING *;
-- name: GetWorkspace :one
SELECT * FROM coding_workspaces WHERE id = ?;
-- name: ListWorkspaces :many
SELECT * FROM coding_workspaces ORDER BY name;
-- name: SetWorkspaceState :execrows
UPDATE coding_workspaces SET state = ?, last_error = ? WHERE id = ?;
-- name: DeleteWorkspace :exec
DELETE FROM coding_workspaces WHERE id = ?;
-- name: CreateConsole :one
INSERT INTO coding_consoles (workspace_id, tool, folder, sleep_minutes, created_at, task) VALUES (?, ?, ?, ?, ?, ?) RETURNING *;
-- name: ListConsoles :many
SELECT * FROM coding_consoles ORDER BY id;
-- name: GetConsole :one
SELECT c.*, w.name AS workspace, w.state AS workspace_state FROM coding_consoles c JOIN coding_workspaces w ON w.id = c.workspace_id WHERE c.id = ?;
-- name: SetConsoleStarted :execrows
UPDATE coding_consoles SET started = 1, task = '' WHERE id = ?;
-- name: UpdateConsole :execrows
UPDATE coding_consoles SET title = ?, sleep_minutes = ? WHERE id = ?;
-- name: DeleteConsole :exec
DELETE FROM coding_consoles WHERE id = ?;
-- name: DeleteAllWorkspaces :exec
DELETE FROM coding_workspaces;
-- name: KeepWorkspace :exec
INSERT INTO coding_workspaces (id, name, state, last_error, created_at) VALUES (?, ?, ?, ?, ?);
-- name: KeepConsole :exec
INSERT INTO coding_consoles (id, workspace_id, tool, folder, sleep_minutes, started, created_at, title, signaled_at, task) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
-- name: SignalConsole :execrows
UPDATE coding_consoles SET signaled_at = sqlc.arg(at) WHERE id = sqlc.arg(id) AND signaled_at < sqlc.arg(at);
-- name: GetCodingPlan :one
SELECT * FROM coding_plans WHERE console_id = ?;
-- name: ListCodingPlans :many
SELECT * FROM coding_plans;
-- name: SetCodingPlan :exec
INSERT INTO coding_plans (console_id, enabled, days, minute, task, limit_minutes, done_at) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (console_id) DO UPDATE SET enabled = excluded.enabled, days = excluded.days, minute = excluded.minute, task = excluded.task,
    limit_minutes = excluded.limit_minutes, done_at = excluded.done_at;
-- name: SetCodingPlanDone :exec
UPDATE coding_plans SET done_at = ? WHERE console_id = ?;
-- name: SetCodingPlanStop :exec
UPDATE coding_plans SET stop_at = ? WHERE console_id = ?;
-- name: ClaimCodingPlanStop :execrows
UPDATE coding_plans SET stop_at = 0 WHERE console_id = ? AND stop_at = ?;
-- name: KeepCodingPlan :exec
INSERT INTO coding_plans (console_id, enabled, days, minute, task, limit_minutes, done_at, stop_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?);
-- name: MarkConsoleStarted :execrows
UPDATE coding_consoles SET started = 1 WHERE id = ?;
