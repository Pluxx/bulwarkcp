-- Queries of Docker stacks.
-- name: CreateStack :one
INSERT INTO stacks (name, recipe, compose, fields_enc, env_enc, limits, ports, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;
-- name: GetStack :one
SELECT * FROM stacks WHERE id = ?;
-- name: ListStacks :many
SELECT * FROM stacks ORDER BY name;
-- name: SetStackSpec :exec
UPDATE stacks SET recipe = ?, compose = ?, fields_enc = ?, env_enc = ?, limits = ?, ports = ?, state = ?, last_error = ? WHERE id = ?;
-- name: SetStackState :exec
UPDATE stacks SET state = ?, last_error = ? WHERE id = ?;
-- name: DeleteStack :exec
DELETE FROM stacks WHERE id = ?;
-- name: CountStackJobs :one
SELECT count(*) FROM jobs WHERE stack_id = ? AND state IN ('queued', 'running');
-- name: AddStackRule :exec
INSERT INTO firewall_rules (stack_id, port, protocol, sources, comment, enabled) VALUES (?, ?, ?, ?, ?, ?);
-- name: DeleteStackRules :exec
DELETE FROM firewall_rules WHERE stack_id = ?;
-- name: EnableStackRules :exec
UPDATE firewall_rules SET enabled = ? WHERE stack_id = ?;
