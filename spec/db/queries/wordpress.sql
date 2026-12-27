-- Queries of the WordPress area.
-- name: GetWordPress :one
SELECT * FROM wordpress WHERE site_id = ?;
-- name: WordPressDue :many
SELECT sites.* FROM sites LEFT JOIN wordpress ON wordpress.site_id = sites.id
WHERE sites.app = 'wordpress' AND sites.state = 'active' AND COALESCE(wordpress.tried_at, 0) < sqlc.arg(before) ORDER BY sites.id LIMIT 200;
-- name: TryWordPress :exec
INSERT INTO wordpress (site_id, tried_at) VALUES (?, ?) ON CONFLICT (site_id) DO UPDATE SET tried_at = excluded.tried_at;
-- name: SetWordPress :exec
INSERT INTO wordpress (site_id, version, updates, checked_at) VALUES (?, ?, ?, ?)
ON CONFLICT (site_id) DO UPDATE SET version = excluded.version, updates = excluded.updates, checked_at = excluded.checked_at;
-- name: SetWordPressAuto :exec
INSERT INTO wordpress (site_id, auto_update) VALUES (?, ?) ON CONFLICT (site_id) DO UPDATE SET auto_update = excluded.auto_update;
-- name: SetWordPressExtensions :exec
INSERT INTO wordpress (site_id, version, extensions, extensions_at) VALUES (?, ?, ?, ?)
ON CONFLICT (site_id) DO UPDATE SET version = excluded.version, extensions = excluded.extensions, extensions_at = excluded.extensions_at;
-- name: SetWordPressHoles :exec
UPDATE wordpress SET holes = ?, holes_at = ? WHERE site_id = ?;
-- name: ClearWordPressHoles :exec
UPDATE wordpress SET holes = '[]', holes_at = 0;
-- name: ListWordPress :many
SELECT wordpress.*, sites.name, sites.state FROM wordpress JOIN sites ON sites.id = wordpress.site_id
WHERE sites.state <> 'trashed' ORDER BY sites.name LIMIT 1000;
