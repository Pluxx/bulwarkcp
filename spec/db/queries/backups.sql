-- Queries of the backups area.
-- name: BackupTargetNamed :one
SELECT count(*) FROM backup_targets WHERE name = ?;
-- name: CreateBackupTarget :one
INSERT INTO backup_targets (id, name, repository, password_enc, env_enc, cloud_enc, created_at) VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'backup_targets'), ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: GetBackupTarget :one
SELECT * FROM backup_targets WHERE id = ?;
-- name: ListBackupTargets :many
SELECT * FROM backup_targets ORDER BY name;
-- name: DeleteBackupTarget :execrows
DELETE FROM backup_targets WHERE id = ?;
-- name: CountActivePlansOfTarget :one
SELECT count(*) FROM backup_plans WHERE (target_id = sqlc.arg(target_id) OR second_target_id = sqlc.arg(target_id)) AND enabled = 1;
-- name: SetCloudToken :execrows
-- Only over the value that was read: a new sign-in in the meantime counts more.
UPDATE backup_targets SET cloud_enc = sqlc.arg(cloud_enc), signed_out = 0 WHERE id = sqlc.arg(id) AND cloud_enc = sqlc.arg(old);
-- name: SetCloudAccount :execrows
UPDATE backup_targets SET cloud_enc = ?, signed_out = 0 WHERE id = ?;
-- name: SetSignedOut :execrows
UPDATE backup_targets SET signed_out = 1 WHERE id = sqlc.arg(id) AND cloud_enc = sqlc.arg(old);
-- name: SetTargetCheckDays :execrows
UPDATE backup_targets SET check_days = ?, check_load = ?, check_next_at = ? WHERE id = ?;
-- name: SetTargetCheckNext :exec
UPDATE backup_targets SET check_next_at = ? WHERE id = ?;
-- name: SetTargetCheckStarted :exec
UPDATE backup_targets SET check_run_at = ? WHERE id = ?;
-- name: SetTargetPartRead :exec
UPDATE backup_targets SET check_part = ? WHERE id = ?;
-- name: SetTargetCheckOk :exec
UPDATE backup_targets SET check_ok_at = ? WHERE id = ?;
-- name: ListSitesOfTarget :many
SELECT sqlc.embed(sites), sqlc.embed(backup_plans) FROM sites JOIN backup_plans ON backup_plans.site_id = sites.id
WHERE (backup_plans.target_id = sqlc.arg(target_id) OR backup_plans.second_target_id = sqlc.arg(target_id)) AND backup_plans.format = 'snapshots'
  AND backup_plans.enabled = 1 AND sites.state IN ('active', 'suspended', 'failed')
  AND NOT EXISTS (SELECT 1 FROM rebuild_items i WHERE i.kind = 'site' AND i.name = sites.name AND i.state NOT IN ('done', 'skipped'))
ORDER BY sites.name;
-- name: SetBackupTried :exec
UPDATE backup_plans SET tried_at = CASE WHEN target_id = sqlc.arg(target_id) THEN sqlc.arg(at) ELSE tried_at END,
    second_tried_at = CASE WHEN second_target_id = sqlc.arg(target_id) THEN sqlc.arg(at) ELSE second_tried_at END
WHERE site_id = sqlc.arg(site_id);
-- name: ListBackupNotes :many
SELECT value FROM settings WHERE key GLOB 'backup.notes.*';
-- name: CountStackBackupsAt :one
SELECT count(*) FROM stack_backups WHERE target_id = ?;
-- name: ListActivePlanTargets :many
SELECT backup_targets.repository, backup_plans.format FROM backup_plans JOIN backup_targets ON backup_targets.id IN (backup_plans.target_id, backup_plans.second_target_id)
WHERE backup_plans.enabled = 1;

-- name: GetBackupPlan :one
SELECT * FROM backup_plans WHERE site_id = ?;
-- name: ListBackupPlans :many
SELECT backup_plans.* FROM backup_plans JOIN sites ON sites.id = backup_plans.site_id WHERE sites.state != 'trashed' ORDER BY backup_plans.site_id;
-- name: SetBackupPlan :exec
INSERT INTO backup_plans (site_id, target_id, second_target_id, format, zip_password_enc, hour, keep_daily, keep_weekly, keep_monthly, enabled) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (site_id) DO UPDATE SET target_id = excluded.target_id, hour = excluded.hour, keep_daily = excluded.keep_daily,
    keep_weekly = excluded.keep_weekly, keep_monthly = excluded.keep_monthly, enabled = excluded.enabled,
    format = excluded.format, zip_password_enc = excluded.zip_password_enc,
    last_run_at = CASE WHEN target_id = excluded.target_id THEN last_run_at ELSE 0 END,
    last_ok_at = CASE WHEN target_id = excluded.target_id THEN last_ok_at ELSE 0 END,
    stored_bytes = CASE WHEN target_id = excluded.target_id THEN stored_bytes ELSE 0 END,
    second_run_at = CASE WHEN second_target_id IS excluded.second_target_id THEN second_run_at ELSE 0 END,
    second_ok_at = CASE WHEN second_target_id IS excluded.second_target_id THEN second_ok_at ELSE 0 END,
    second_stored_bytes = CASE WHEN second_target_id IS excluded.second_target_id THEN second_stored_bytes ELSE 0 END,
    tried_at = CASE WHEN target_id = excluded.target_id THEN tried_at ELSE 0 END,
    second_tried_at = CASE WHEN second_target_id IS excluded.second_target_id THEN second_tried_at ELSE 0 END,
    second_target_id = excluded.second_target_id;
-- name: ListActiveBackupPlans :many
-- Without sites that wait for their data after a move: backups of an empty site would push out the good ones.
SELECT sqlc.embed(backup_plans), sites.name FROM backup_plans JOIN sites ON sites.id = backup_plans.site_id
WHERE backup_plans.enabled = 1 AND sites.state IN ('active', 'suspended', 'failed')
  AND NOT EXISTS (SELECT 1 FROM rebuild_items i WHERE i.kind = 'site' AND i.name = sites.name AND i.state NOT IN ('done', 'skipped'))
ORDER BY backup_plans.site_id;
-- name: SetBackupStarted :exec
UPDATE backup_plans SET last_run_at = ? WHERE site_id = ?;
-- name: RepeatCanceledBackup :exec
UPDATE backup_plans SET last_run_at = 0 WHERE backup_plans.site_id = sqlc.arg(site_id) AND EXISTS (
    SELECT 1 FROM jobs j WHERE j.site_id = backup_plans.site_id AND j.kind = 'backup.run' AND j.state = 'canceled' AND j.finished_at >= sqlc.arg(since));
-- name: SetBackupOk :exec
UPDATE backup_plans SET last_ok_at = ? WHERE site_id = ?;

-- name: SetSecondBackupRun :exec
UPDATE backup_plans SET second_run_at = ? WHERE site_id = ?;
-- name: SetSecondBackupOk :exec
UPDATE backup_plans SET second_ok_at = ? WHERE site_id = ?;

-- name: SetBackupStored :exec
UPDATE backup_plans SET stored_bytes = ? WHERE site_id = ?;
-- name: SetSecondBackupStored :exec
UPDATE backup_plans SET second_stored_bytes = ? WHERE site_id = ?;

-- name: AddBackupFile :exec
INSERT INTO backup_files (site_id, target_id, name, sha256, size, password_enc, created_at) VALUES (?, ?, ?, ?, ?, ?, ?);
-- name: ListBackupFiles :many
SELECT * FROM backup_files WHERE site_id = ? AND target_id = ? ORDER BY created_at DESC;
-- name: ListBackupFileIDs :many
SELECT DISTINCT sha256 FROM backup_files WHERE site_id = ?;
-- name: ListAllBackupFiles :many
SELECT * FROM backup_files;
-- name: DeleteBackupFile :exec
DELETE FROM backup_files WHERE id = ?;

-- name: InterruptedBackups :many
SELECT site_id FROM jobs WHERE state = 'running' AND kind = 'backup.run';
-- name: BackupPending :one
SELECT EXISTS (SELECT 1 FROM jobs WHERE site_id = ? AND kind = 'backup.run' AND state IN ('queued', 'running'));
-- name: DeleteBackupNotes :exec
DELETE FROM settings WHERE key = ?;

-- name: ListBackupMarks :many
SELECT * FROM backup_marks WHERE site_id = ? AND target_id = ?;
-- name: CountBackupMarks :one
SELECT count(*) FROM backup_marks WHERE site_id = ?;
-- name: SetBackupNote :exec
INSERT INTO backup_marks (site_id, target_id, backup_id, note) VALUES (?, ?, ?, ?)
ON CONFLICT (site_id, target_id, backup_id) DO UPDATE SET note = excluded.note;
-- name: ClearBackupNote :exec
UPDATE backup_marks SET note = '' WHERE site_id = ? AND target_id = ? AND backup_id = ?;
-- name: SetBackupKeep :exec
INSERT INTO backup_marks (site_id, target_id, backup_id, keep) VALUES (?, ?, ?, ?)
ON CONFLICT (site_id, target_id, backup_id) DO UPDATE SET keep = excluded.keep;
-- name: MoveBackupMark :exec
-- restic gives a tagged snapshot a new ID.
UPDATE backup_marks SET backup_id = sqlc.arg(to_id) WHERE site_id = sqlc.arg(site_id) AND target_id = sqlc.arg(target_id) AND backup_id = sqlc.arg(from_id);
-- name: DeleteBackupMark :exec
DELETE FROM backup_marks WHERE site_id = ? AND target_id = ? AND backup_id = ?;
-- name: DropEmptyBackupMarks :exec
DELETE FROM backup_marks WHERE site_id = ? AND note = '' AND keep = 0;
