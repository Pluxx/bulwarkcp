-- Queries of the errors of the sites.
-- name: ListSiteErrors :many
SELECT * FROM site_errors WHERE site_id = ? ORDER BY last_at DESC, id DESC LIMIT 500;
-- name: AddSiteError :one
-- One that comes back after it was marked as done is open again.
INSERT INTO site_errors (site_id, fingerprint, kind, level, message, place, count, first_at, last_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (site_id, fingerprint) DO UPDATE SET count = count + excluded.count, last_at = max(last_at, excluded.last_at),
    state = CASE state WHEN 'done' THEN 'open' ELSE state END
RETURNING *;
-- name: SetSiteErrorState :execrows
UPDATE site_errors SET state = ? WHERE site_id = ? AND id = ?;
-- name: DeleteOldSiteErrors :exec
DELETE FROM site_errors WHERE last_at < ?;
-- name: DeleteAllSiteErrors :exec
DELETE FROM site_errors;
-- name: DeleteAllSiteErrorReads :exec
DELETE FROM site_error_reads;
-- name: SiteErrorsRead :one
SELECT read_until FROM site_error_reads WHERE site_id = ?;
-- name: SetSiteErrorsRead :exec
INSERT INTO site_error_reads (site_id, read_until) VALUES (?, ?) ON CONFLICT (site_id) DO UPDATE SET read_until = excluded.read_until;
-- name: DropSiteErrors :exec
-- Makes room for new ones: first what is done, then what is ignored, then what was seen longest ago.
DELETE FROM site_errors WHERE id IN (SELECT e.id FROM site_errors e WHERE e.site_id = ?
    ORDER BY CASE e.state WHEN 'done' THEN 0 WHEN 'ignored' THEN 1 ELSE 2 END, e.last_at, e.id LIMIT ?);
