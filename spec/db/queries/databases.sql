-- Queries of the databases area.
-- name: CreateDatabase :one
INSERT INTO databases (id, site_id, engine, name, username, password_enc, created_at) VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'databases'), ?, ?, ?, ?, ?, ?) RETURNING *;
-- name: GetDatabase :one
SELECT * FROM databases WHERE id = ?;
-- name: ListDatabases :many
SELECT * FROM databases ORDER BY name, engine;
-- name: DatabasesOfSite :many
SELECT * FROM databases WHERE site_id = ? ORDER BY name, engine;
-- name: CountDatabasesNamed :one
SELECT count(*) FROM databases WHERE name = ?;
-- name: SetDatabaseState :exec
UPDATE databases SET state = ? WHERE id = ?;
-- name: SetDatabasePassword :exec
UPDATE databases SET password_enc = ? WHERE id = ?;
-- name: SetDatabaseSize :exec
UPDATE databases SET size = ? WHERE engine = ? AND name = ?;
-- name: DeleteDatabase :exec
DELETE FROM databases WHERE id = ?;
