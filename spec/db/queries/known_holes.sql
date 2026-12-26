-- Queries of the known holes in PHP packages.
-- name: ListKnownHoles :many
SELECT known_holes.*, sites.name FROM known_holes JOIN sites ON sites.id = known_holes.site_id
WHERE sites.state <> 'trashed' ORDER BY sites.name LIMIT 1000;
-- name: SetKnownHoles :exec
INSERT INTO known_holes (site_id, packages, holes, checked_at) VALUES (?, ?, ?, ?)
ON CONFLICT (site_id) DO UPDATE SET packages = excluded.packages, holes = excluded.holes, checked_at = excluded.checked_at;
-- name: DeleteKnownHoles :exec
DELETE FROM known_holes WHERE site_id = ?;
-- name: DeleteAllKnownHoles :exec
DELETE FROM known_holes;
