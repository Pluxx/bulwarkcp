-- Queries of the backup of the panel itself, and of setting up a server again after its return.
-- name: GetPanelBackupPlan :one
SELECT * FROM panel_backup_plan WHERE id = 1;
-- name: SetPanelBackupPlan :exec
-- A new target has no backup yet, so the next one is due at once.
INSERT INTO panel_backup_plan (id, target_id, password_enc, hour, keep_daily, keep_weekly, keep_monthly, enabled) VALUES (1, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET password_enc = excluded.password_enc, hour = excluded.hour, keep_daily = excluded.keep_daily, keep_weekly = excluded.keep_weekly,
    keep_monthly = excluded.keep_monthly, enabled = excluded.enabled,
    last_run_at = CASE WHEN target_id = excluded.target_id THEN last_run_at ELSE 0 END,
    last_ok_at = CASE WHEN target_id = excluded.target_id THEN last_ok_at ELSE 0 END,
    stored_bytes = CASE WHEN target_id = excluded.target_id THEN stored_bytes ELSE 0 END,
    target_id = excluded.target_id;
-- name: SetPanelBackupStarted :exec
UPDATE panel_backup_plan SET last_run_at = ?;
-- name: SetPanelBackupOk :exec
-- Not for a target that somebody chose meanwhile.
UPDATE panel_backup_plan SET last_ok_at = ?, stored_bytes = ? WHERE target_id = ?;
-- name: CountPanelPlansOfTarget :one
-- Also a switched-off one: deleting its target would delete the password with it.
SELECT count(*) FROM panel_backup_plan WHERE target_id = ?;
-- name: ActivePanelPlanTarget :many
SELECT backup_targets.repository FROM panel_backup_plan JOIN backup_targets ON backup_targets.id = panel_backup_plan.target_id WHERE panel_backup_plan.enabled = 1;

-- name: OpenJobsOfStack :many
SELECT * FROM jobs WHERE stack_id = ? AND state IN ('queued', 'running');
-- name: ListRebuildItems :many
-- In the order in which they need each other.
SELECT * FROM rebuild_items ORDER BY CASE kind WHEN 'component' THEN 0 WHEN 'site' THEN 1 ELSE 2 END, id;
-- name: CountOpenRebuildItems :one
SELECT count(*) FROM rebuild_items WHERE kind = ? AND name = ? AND state NOT IN ('done', 'skipped');
-- name: AddRebuildItem :exec
INSERT INTO rebuild_items (kind, name) VALUES (?, ?) ON CONFLICT (kind, name) DO NOTHING;
-- name: SetRebuildItem :exec
UPDATE rebuild_items SET state = ?, error = ? WHERE id = ?;
-- name: RetryRebuildItems :execrows
UPDATE rebuild_items SET state = 'waiting', error = '' WHERE state IN ('waiting', 'failed');
-- name: FailRunningRebuildItems :exec
UPDATE rebuild_items SET state = 'failed', error = ? WHERE state = 'running';
-- name: DeleteRebuildItems :exec
DELETE FROM rebuild_items;

-- For a database that moves to another server.
-- name: CancelOpenJobs :exec
UPDATE jobs SET state = 'canceled', error = ?, finished_at = ?, args_enc = x'' WHERE state IN ('queued', 'running');
-- name: ResolveOldAlerts :exec
-- Those about guessed passwords stay: the account is the same one here.
UPDATE alerts SET resolved_at = ? WHERE resolved_at = 0 AND key NOT LIKE 'sign-in:%';
-- name: DeleteSetting :exec
DELETE FROM settings WHERE key = ?;
-- name: DeleteOwnFirewallRules :exec
-- All but those of stacks.
DELETE FROM firewall_rules WHERE stack_id IS NULL;
-- name: ForgetDisks :exec
DELETE FROM disk_health;
-- name: DropLostCertificate :exec
-- Without its files a site works only when nothing refers to it. Somebody requests it again.
UPDATE certificates SET state = 'failed', not_after = 0, last_error = ? WHERE id = ?;
