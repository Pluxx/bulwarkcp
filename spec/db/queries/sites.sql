-- name: CreateSite :one
INSERT INTO sites (name, config, state, parent_id, created_at) VALUES (?, ?, 'pending', ?, ?) RETURNING *;
-- name: GetSite :one
SELECT * FROM sites WHERE id = ?;
-- name: ListSites :many
SELECT * FROM sites ORDER BY name;
-- name: ListSiteIDs :many
SELECT id FROM sites;
-- name: SetSiteConfig :exec
UPDATE sites SET config = ? WHERE id = ?;
-- name: SetSiteApp :exec
UPDATE sites SET app = ? WHERE id = ?;
-- name: SetSiteState :exec
UPDATE sites SET state = ?, last_error = ? WHERE id = ?;
-- name: FailSite :one
-- A suspended site stays suspended: only resuming lifts that, never a failed change. One in the trash stays there.
UPDATE sites SET state = CASE WHEN state IN ('suspended', 'trashed') THEN state ELSE 'failed' END, last_error = ? WHERE id = ? RETURNING state;
-- name: SetSiteCertificate :exec
UPDATE sites SET certificate_id = ? WHERE id = ?;
-- name: SetSiteDisk :exec
UPDATE sites SET disk_bytes = ? WHERE id = ?;
-- name: SetTrashID :exec
UPDATE sites SET trash_id = ? WHERE id = ?;
-- name: MoveSiteToTrash :exec
UPDATE sites SET suspended = CASE state WHEN 'suspended' THEN 1 ELSE 0 END, state = 'trashed', last_error = '', trashed_at = ? WHERE id = ?;
-- name: TakeSiteFromTrash :one
UPDATE sites SET state = CASE suspended WHEN 0 THEN 'pending' ELSE 'suspended' END, suspended = 0, trash_id = '', trashed_at = 0 WHERE id = ? RETURNING *;
-- name: SuspendTrashedSite :exec
UPDATE sites SET suspended = ? WHERE id = ? AND state = 'trashed';
-- name: ExpiredTrash :many
SELECT * FROM sites WHERE state = 'trashed' AND trashed_at < ?;
-- name: DeleteSite :exec
DELETE FROM sites WHERE id = ?;
-- name: AddSiteDomain :exec
INSERT INTO site_domains (domain, site_id) VALUES (?, ?);
-- name: DeleteSiteDomains :exec
DELETE FROM site_domains WHERE site_id = ?;
-- name: SiteOfDomain :one
SELECT site_id FROM site_domains WHERE domain = ?;
-- name: SitesOfCertificate :many
SELECT * FROM sites WHERE certificate_id = ?;
-- name: SetEnv :exec
INSERT INTO site_env (site_id, name, value_enc) VALUES (?, ?, ?) ON CONFLICT (site_id, name) DO UPDATE SET value_enc = excluded.value_enc;
-- name: DeleteEnv :execrows
DELETE FROM site_env WHERE site_id = ? AND name = ?;
-- name: ListEnv :many
SELECT * FROM site_env WHERE site_id = ? ORDER BY name;
-- name: AddSshKey :one
INSERT INTO ssh_keys (site_id, name, public_key, created_at, shell, commands) VALUES (?, ?, ?, ?, ?, ?) RETURNING id;
-- name: ListSshKeys :many
SELECT * FROM ssh_keys WHERE site_id = ? ORDER BY id;
-- name: DeleteSshKey :execrows
DELETE FROM ssh_keys WHERE id = ? AND site_id = ?;
-- name: ListShellKeys :many
SELECT public_key FROM ssh_keys WHERE shell = 1 ORDER BY id;
-- name: FindShellKeys :many
-- More than one row means that the key is ambiguous and opens nothing. barred counts the customers who may not use SSH.
SELECT k.id, k.name, k.commands, s.id AS site_id, s.name AS site, s.state,
    (SELECT count(*) FROM site_grants g JOIN customers c ON c.user_id = g.user_id JOIN users u ON u.id = g.user_id
        WHERE g.site_id = s.id AND (c.shell = 0 OR u.disabled <> 0)) AS barred
FROM ssh_keys k JOIN sites s ON s.id = k.site_id WHERE k.shell = 1 AND k.public_key = ?;
-- name: SitesWithKey :many
SELECT DISTINCT site_id FROM ssh_keys WHERE public_key = ?;
-- name: SetSiteLogin :exec
INSERT INTO site_logins (site_id, username, hash) VALUES (?, ?, ?) ON CONFLICT (site_id, username) DO UPDATE SET hash = excluded.hash;
-- name: DeleteSiteLogin :execrows
DELETE FROM site_logins WHERE site_id = ? AND username = ?;
-- name: ListSiteLogins :many
SELECT * FROM site_logins WHERE site_id = ? ORDER BY username;
