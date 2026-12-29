-- Queries of Docker stacks.
-- name: CreateStack :one
INSERT INTO stacks (id, name, recipe, compose, fields_enc, env_enc, limits, ports, created_at) VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'stacks'), ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;
-- name: GetStack :one
SELECT * FROM stacks WHERE id = ?;
-- name: ListStacks :many
SELECT * FROM stacks ORDER BY name;
-- name: SetStackSpec :exec
-- Only jobs.StoreStack uses it, which takes the whole stack, so that no part of it can be forgotten.
UPDATE stacks SET recipe = ?, compose = ?, fields_enc = ?, env_enc = ?, limits = ?, ports = ?, modules = ?, background = ?, state = ?, last_error = ? WHERE id = ?;
-- name: SetStackState :exec
UPDATE stacks SET state = ?, last_error = ? WHERE id = ?;
-- name: DeleteStack :exec
DELETE FROM stacks WHERE id = ?;
-- name: ListBackgroundStacks :many
-- Stacks that a module looks after, whatever their state.
SELECT * FROM stacks WHERE background = 1 ORDER BY id;
-- name: SetStackModules :exec
UPDATE stacks SET modules = ?, background = ? WHERE id = ?;
-- name: SetStackAutoUpdate :execrows
UPDATE stacks SET auto_update = ?, auto_update_hour = ?, auto_update_at = ? WHERE id = ?;
-- name: ListAutoUpdateStacks :many
SELECT * FROM stacks WHERE auto_update = 1 AND state = 'active' AND recipe <> ''
  AND NOT EXISTS (SELECT 1 FROM rebuild_items i WHERE i.kind = 'stack' AND i.name = stacks.name AND i.state NOT IN ('done', 'skipped'))
ORDER BY auto_update_at, id;
-- name: SetStackAutoUpdateLooked :exec
UPDATE stacks SET auto_update_at = ? WHERE id = ?;
-- name: SetStackFailedUpdate :exec
UPDATE stacks SET failed_update = ? WHERE id = ?;
-- name: CountStackJobs :one
SELECT count(*) FROM jobs WHERE stack_id = ? AND state IN ('queued', 'running');
-- name: AddStackRule :exec
INSERT INTO firewall_rules (id, stack_id, port, protocol, sources, comment, enabled) VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'firewall_rules'), ?, ?, ?, ?, ?, ?);
-- name: DeleteStackRules :exec
DELETE FROM firewall_rules WHERE stack_id = ?;
-- name: EnableStackRules :exec
UPDATE firewall_rules SET enabled = ? WHERE stack_id = ?;

-- name: GetStackBackupPlan :one
SELECT * FROM stack_backup_plans WHERE stack_id = ?;
-- name: SetStackBackupPlan :exec
INSERT INTO stack_backup_plans (stack_id, target_id, hour, keep_daily, keep_weekly, keep_monthly, stop, enabled, changed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (stack_id) DO UPDATE SET target_id = excluded.target_id, hour = excluded.hour, keep_daily = excluded.keep_daily,
    keep_weekly = excluded.keep_weekly, keep_monthly = excluded.keep_monthly, stop = excluded.stop, enabled = excluded.enabled, changed_at = excluded.changed_at,
    stored_bytes = CASE WHEN target_id = excluded.target_id THEN stored_bytes ELSE 0 END;
-- name: DeleteStackBackupPlan :execrows
DELETE FROM stack_backup_plans WHERE stack_id = ?;
-- name: ListActiveStackBackupPlans :many
SELECT sqlc.embed(stack_backup_plans), stacks.name FROM stack_backup_plans JOIN stacks ON stacks.id = stack_backup_plans.stack_id
WHERE stack_backup_plans.enabled = 1 AND stacks.state IN ('active', 'stopped', 'failed')
  AND NOT EXISTS (SELECT 1 FROM rebuild_items i WHERE i.kind = 'stack' AND i.name = stacks.name AND i.state NOT IN ('done', 'skipped'))
ORDER BY stack_backup_plans.stack_id;
-- name: CountActiveStackPlansOfTarget :one
SELECT count(*) FROM stack_backup_plans WHERE target_id = ? AND enabled = 1;
-- name: ListActiveStackPlanTargets :many
SELECT backup_targets.repository FROM stack_backup_plans JOIN backup_targets ON backup_targets.id = stack_backup_plans.target_id WHERE stack_backup_plans.enabled = 1;
-- name: SetStackBackupStarted :exec
UPDATE stack_backup_plans SET last_run_at = ? WHERE stack_id = ?;
-- name: SetStackBackupOk :exec
UPDATE stack_backup_plans SET last_ok_at = ?, stored_bytes = ? WHERE stack_id = ?;

-- name: AddStackBackup :exec
INSERT INTO stack_backups (snapshot, target_id, stack_id, reason, recipe, compose, fields_enc, env_enc, limits, ports, modules, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
-- name: ListStackBackups :many
SELECT * FROM stack_backups WHERE stack_id = ? AND target_id = ? ORDER BY created_at DESC;
-- name: DeleteStackBackup :exec
DELETE FROM stack_backups WHERE target_id = ? AND snapshot = ?;
-- name: LastSafetyBackup :one
SELECT * FROM stack_backups WHERE stack_id = ? AND reason <> '' ORDER BY created_at DESC, rowid DESC LIMIT 1;
-- name: OpenStackBackupJobs :one
SELECT count(*) FROM jobs WHERE kind = 'stack.backup' AND state IN ('queued', 'running');
-- name: StacksWithoutBackup :many
SELECT name FROM stacks s WHERE NOT EXISTS (SELECT 1 FROM stack_backup_plans p WHERE p.stack_id = s.id AND p.enabled = 1) ORDER BY name;
-- name: SetStackImages :exec
UPDATE stacks SET images = ?, images_at = ? WHERE id = ?;
