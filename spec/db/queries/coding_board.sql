-- Queries of the boards of workspaces, see ADR 050.
-- name: SetBoard :exec
UPDATE coding_workspaces SET board = ? WHERE id = ?;
-- name: ListCards :many
SELECT * FROM coding_cards WHERE workspace_id = ? ORDER BY id;
-- name: CountCards :one
SELECT count(*) FROM coding_cards WHERE workspace_id = ?;
-- name: ListCardLinks :many
SELECT id, link FROM coding_cards WHERE workspace_id = ? AND link <> '';
-- name: ListAllCards :many
SELECT * FROM coding_cards ORDER BY id;
-- name: GetCard :one
SELECT * FROM coding_cards WHERE id = ?;
-- name: CreateCard :one
INSERT INTO coding_cards (workspace_id, title, text, tool, folder, source_id, link, hidden, cut, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;
-- name: UpdateCard :execrows
UPDATE coding_cards SET title = ?, text = ?, tool = ?, folder = ?, source_id = ?, version = version + 1 WHERE id = ? AND version = ? AND state = 'todo';
-- name: DeleteCard :execrows
DELETE FROM coding_cards WHERE id = ? AND state <> 'started';
-- name: StartCard :execrows
UPDATE coding_cards SET state = 'started', console_id = ?, started_at = ? WHERE id = ? AND version = ? AND state = 'todo';
-- name: UnstartCard :exec
UPDATE coding_cards SET state = 'todo', console_id = 0, started_at = 0 WHERE id = ? AND console_id = ? AND state = 'started';
-- name: EndCard :execrows
UPDATE coding_cards SET state = sqlc.arg(state), branch = sqlc.arg(branch), done_at = sqlc.arg(done_at) WHERE id = sqlc.arg(id) AND state <> sqlc.arg(state);
-- name: DeleteOldCards :exec
DELETE FROM coding_cards WHERE state = 'done' AND done_at < ?;
-- name: DeleteAllCards :exec
DELETE FROM coding_cards;
-- name: KeepCard :exec
INSERT INTO coding_cards (id, workspace_id, title, text, tool, folder, state, version, console_id, source_id, branch, link, hidden, cut, created_at, started_at, done_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
-- name: HeldFolders :many
SELECT c.id, c.folder FROM coding_cards c JOIN coding_workspaces w ON w.id = c.workspace_id AND w.board = 1 WHERE c.workspace_id = ? AND c.state = 'started';
-- name: ListSources :many
SELECT * FROM coding_sources WHERE workspace_id = ? ORDER BY id;
-- name: ListAllSources :many
SELECT * FROM coding_sources ORDER BY id;
-- name: GetSource :one
SELECT * FROM coding_sources WHERE id = ?;
-- name: CreateSource :one
INSERT INTO coding_sources (workspace_id, kind, host, project, folder, key_enc) VALUES (?, ?, ?, ?, ?, ?) RETURNING *;
-- name: DeleteSource :exec
DELETE FROM coding_sources WHERE id = ?;
-- name: DeleteAllSources :exec
DELETE FROM coding_sources;
-- name: KeepSource :exec
INSERT INTO coding_sources (id, workspace_id, kind, host, project, folder, key_enc) VALUES (?, ?, ?, ?, ?, ?, ?);
