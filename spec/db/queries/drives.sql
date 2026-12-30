-- Queries of the drives in the file manager. Each one that reads an account names the person.
-- name: CreateDrive :one
INSERT INTO drives (user_id, name, kind, account, account_enc, created_at, used_at) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: GetDrive :one
SELECT * FROM drives WHERE id = ? AND user_id = ?;
-- name: ListDrives :many
SELECT id, name, kind, account, signed_out, created_at, used_at FROM drives WHERE user_id = ? ORDER BY name;
-- name: CountDrives :one
SELECT count(*) FROM drives WHERE user_id = ?;
-- name: ListAllDrives :many
-- For owners: that they exist, without their names and accounts.
SELECT d.id, d.kind, d.created_at, d.used_at, u.email FROM drives d JOIN users u ON u.id = d.user_id ORDER BY u.email, d.id;
-- name: DriveToDrop :one
SELECT * FROM drives WHERE id = ?;
-- name: DeleteDrive :execrows
DELETE FROM drives WHERE id = ?;
-- name: DeleteDrivesOf :exec
DELETE FROM drives WHERE user_id = ?;
-- name: ListIdleDrives :many
SELECT * FROM drives WHERE used_at < ?;
-- name: SetDriveToken :execrows
-- Only over the value that was read: a new sign-in in the meantime counts more.
UPDATE drives SET account_enc = sqlc.arg(account_enc), signed_out = 0 WHERE id = sqlc.arg(id) AND account_enc = sqlc.arg(old);
-- name: SetDriveAccount :execrows
UPDATE drives SET account = ?, account_enc = ?, signed_out = 0, used_at = ? WHERE id = ? AND user_id = ?;
-- name: SetDriveSignedOut :execrows
UPDATE drives SET signed_out = 1 WHERE id = sqlc.arg(id) AND account_enc = sqlc.arg(old);
-- name: SetDriveUsed :exec
UPDATE drives SET used_at = ? WHERE id = ?;
-- name: DeleteAllDrives :exec
-- For a restore and for the copy that goes into a backup.
DELETE FROM drives;
-- name: DeleteDriveCopyJobs :exec
-- Their logs, which name files of drives, go with them.
DELETE FROM jobs WHERE kind = 'drive.copy';
-- name: DeleteJobLogEvents :exec
DELETE FROM events WHERE type = 'job.log';
-- name: OpenDriveCopyJobs :many
SELECT * FROM jobs WHERE kind = 'drive.copy' AND state IN ('queued', 'running');
