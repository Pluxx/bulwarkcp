-- Queries of apps in containers.
-- name: CreateApp :exec
INSERT INTO apps (site_id, stack_id, config, env_enc, registry_enc, database_enc, created_at) VALUES (?, ?, ?, ?, ?, ?, ?);
-- name: GetApp :one
SELECT * FROM apps WHERE site_id = ?;
-- name: AppOfStack :one
SELECT * FROM apps WHERE stack_id = ?;
-- name: ListApps :many
SELECT a.site_id, a.stack_id, a.config, a.release, s.name, s.state AS site_state, s.config AS site_config, k.state AS stack_state, k.last_error,
  CAST(coalesce(r.image, '') AS TEXT) AS image, CAST(coalesce(r.commit_id, '') AS TEXT) AS commit_id,
  CAST(EXISTS (SELECT 1 FROM jobs j WHERE j.site_id = a.site_id AND j.kind LIKE 'app.%' AND j.state IN ('queued', 'running')) AS INTEGER) AS working
FROM apps a JOIN sites s ON s.id = a.site_id JOIN stacks k ON k.id = a.stack_id LEFT JOIN app_releases r ON r.site_id = a.site_id AND r.number = a.release
WHERE a.site_id = coalesce(sqlc.narg(site_id), a.site_id) ORDER BY s.name;
-- name: SetAppConfig :exec
UPDATE apps SET config = ?, env_enc = ?, registry_enc = ?, database_enc = ? WHERE site_id = ?;
-- name: SetAppRelease :exec
UPDATE apps SET release = ?, slot = ? WHERE site_id = ?;
-- name: NextAppRelease :one
UPDATE apps SET next_release = next_release + 1 WHERE site_id = ? RETURNING next_release - 1;
-- name: DeleteApp :exec
DELETE FROM apps WHERE site_id = ?;

-- name: AddAppRelease :exec
INSERT INTO app_releases (site_id, number, image_number, state, image, config, env_enc, actor, created_at) VALUES (?, ?, ?, 'working', ?, ?, ?, ?, ?);
-- name: GetAppRelease :one
SELECT * FROM app_releases WHERE site_id = ? AND number = ?;
-- name: ListAppReleases :many
SELECT * FROM app_releases WHERE site_id = ? ORDER BY number DESC;
-- name: SetAppReleaseImage :exec
UPDATE app_releases SET image_number = ?, digest = ?, image_id = ?, commit_id = ?, size = ? WHERE site_id = ? AND number = ?;
-- name: SetAppReleaseDump :exec
UPDATE app_releases SET dump_size = ? WHERE site_id = ? AND number = ?;
-- name: SetAppReleaseState :exec
UPDATE app_releases SET state = ?, error = ?, live_at = ? WHERE site_id = ? AND number = ?;
-- name: DeleteAppRelease :exec
DELETE FROM app_releases WHERE site_id = ? AND number = ?;

-- name: SetAppDatabaseReady :exec
UPDATE apps SET database_ready = ? WHERE site_id = ?;
-- name: SetAppDatabaseDoomed :exec
UPDATE apps SET database_doomed = ? WHERE site_id = ?;
-- name: ListAppSites :many
SELECT site_id FROM apps;
-- name: CleanAppReleases :exec
-- No release can be in the making while its site has no running job.
UPDATE app_releases SET state = 'failed', error = ? WHERE site_id = ? AND state = 'working';
-- name: QueuedAppUpdate :one
SELECT id FROM jobs WHERE site_id = ? AND kind = 'app.update' AND state = 'queued' ORDER BY id LIMIT 1;
-- name: RequeueJob :exec
-- Work that the end of the worker cut off goes on before anything else with the same lock, because the job keeps its place.
UPDATE jobs SET kind = ?, args_enc = ?, state = 'queued', cancel = 0, started_at = 0 WHERE id = ? AND state = 'running';
