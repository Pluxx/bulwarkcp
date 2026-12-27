-- Queries of the deploy area.
-- name: GetGitDeploy :one
SELECT * FROM git_deploys WHERE site_id = ?;
-- name: SaveGitDeploy :exec
-- The webhook secret stays empty here until SetWebhookSecret.
INSERT INTO git_deploys (site_id, repository, ref, build, shared, keep, webhook_enc) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (site_id) DO UPDATE SET repository = excluded.repository, ref = excluded.ref, build = excluded.build, shared = excluded.shared, keep = excluded.keep;
-- name: DeleteGitDeploy :execrows
DELETE FROM git_deploys WHERE site_id = ?;
-- name: SetWebhookSecret :execrows
UPDATE git_deploys SET webhook_enc = ? WHERE site_id = ?;
-- name: SetDeployed :exec
UPDATE git_deploys SET last_commit = ?, last_deploy_at = ? WHERE site_id = ?;
-- name: QueuedDeploy :one
SELECT id FROM jobs WHERE site_id = ? AND kind = 'site.deploy' AND state = 'queued' ORDER BY id LIMIT 1;
-- name: SetDeployOptions :exec
UPDATE git_deploys SET check_path = ?, previews = ? WHERE site_id = ?;
-- name: ListPreviews :many
SELECT previews.*, sites.name, sites.state, sites.config FROM previews JOIN sites ON sites.id = previews.site_id
WHERE previews.parent_id = ? AND sites.state <> 'trashed' ORDER BY previews.pushed_at DESC;
-- name: AllPreviews :many
SELECT * FROM previews ORDER BY site_id;
-- name: GetPreview :one
SELECT * FROM previews WHERE site_id = ?;
-- name: PreviewOfBranch :one
SELECT * FROM previews WHERE parent_id = ? AND branch = ?;
-- name: AddPreview :exec
INSERT INTO previews (site_id, parent_id, branch, password_enc, pushed_at) VALUES (?, ?, ?, ?, ?);
-- name: TouchPreview :exec
UPDATE previews SET pushed_at = ? WHERE site_id = ?;
-- name: DeletePreview :exec
DELETE FROM previews WHERE site_id = ?;
-- name: GetComposerProject :one
SELECT * FROM composer_projects WHERE site_id = ?;
-- name: SetComposerProject :exec
INSERT INTO composer_projects (site_id, folder, packages, checked_at) VALUES (?, ?, ?, ?)
ON CONFLICT (site_id) DO UPDATE SET folder = excluded.folder, packages = excluded.packages, checked_at = excluded.checked_at;
