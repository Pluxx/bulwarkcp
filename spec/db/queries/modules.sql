-- Queries of the modules, see ADR 032.
-- name: ListModules :many
SELECT * FROM modules ORDER BY name;
-- name: GetModule :one
SELECT * FROM modules WHERE name = ?;
-- name: SetModule :exec
INSERT INTO modules (name, script, sha256, added_at) VALUES (?, ?, ?, ?)
ON CONFLICT (name) DO UPDATE SET previous = CASE WHEN modules.sha256 = excluded.sha256 THEN modules.previous ELSE modules.script END,
    script = excluded.script, sha256 = excluded.sha256, added_at = excluded.added_at;
-- name: DeleteModule :execrows
DELETE FROM modules WHERE name = ?;
-- name: ForgetSettings :exec
-- Settings whose key starts with this text.
DELETE FROM settings WHERE substr(key, 1, length(CAST(sqlc.arg(prefix) AS TEXT))) = CAST(sqlc.arg(prefix) AS TEXT);
-- name: ListModuleNames :many
SELECT name FROM modules;
-- name: ListMemos :many
-- What the ticks of modules have noted, with the time when it was stored.
SELECT key, CAST(COALESCE(CASE WHEN json_valid(value) THEN json_extract(value, '$.at') END, 0) AS INTEGER) AS stored_at FROM settings WHERE key >= 'module.memo:' AND key < 'module.memo;';
-- name: HasModuleWork :one
SELECT CAST(EXISTS (SELECT 1 FROM stacks WHERE background = 1) OR EXISTS (SELECT 1 FROM settings WHERE key >= 'module.memo:' AND key < 'module.memo;') AS INTEGER) AS work;
-- name: CountModules :one
SELECT count(*) FROM modules;
