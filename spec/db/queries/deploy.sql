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
