-- Notes, tags and favourites of sites and stacks.
-- name: GetSiteNotes :one
SELECT * FROM site_notes WHERE site_id = ?;
-- name: SetSiteNotes :exec
INSERT INTO site_notes (site_id, note, tags) VALUES (?, ?, ?) ON CONFLICT (site_id) DO UPDATE SET note = excluded.note, tags = excluded.tags;
-- name: ListSiteTags :many
SELECT site_id, tags FROM site_notes WHERE tags <> '';
-- name: ListSiteFavourites :many
SELECT site_id FROM site_favourites WHERE user_id = ?;
-- name: AddSiteFavourite :exec
INSERT INTO site_favourites (user_id, site_id) VALUES (?, ?) ON CONFLICT DO NOTHING;
-- name: RemoveSiteFavourite :exec
DELETE FROM site_favourites WHERE user_id = ? AND site_id = ?;
-- name: GetStackNotes :one
SELECT * FROM stack_notes WHERE stack_id = ?;
-- name: SetStackNotes :exec
INSERT INTO stack_notes (stack_id, note, tags) VALUES (?, ?, ?) ON CONFLICT (stack_id) DO UPDATE SET note = excluded.note, tags = excluded.tags;
-- name: ListStackTags :many
SELECT stack_id, tags FROM stack_notes WHERE tags <> '';
-- name: ListStackFavourites :many
SELECT stack_id FROM stack_favourites WHERE user_id = ?;
-- name: AddStackFavourite :exec
INSERT INTO stack_favourites (user_id, stack_id) VALUES (?, ?) ON CONFLICT DO NOTHING;
-- name: RemoveStackFavourite :exec
DELETE FROM stack_favourites WHERE user_id = ? AND stack_id = ?;
