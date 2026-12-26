-- Rules with a stack_id belong to their stack and change only with it.
-- name: ListFirewallRules :many
SELECT sqlc.embed(firewall_rules), coalesce(stacks.name, '') AS stack FROM firewall_rules LEFT JOIN stacks ON stacks.id = firewall_rules.stack_id
ORDER BY firewall_rules.port, firewall_rules.id;
-- name: GetFirewallRule :one
SELECT * FROM firewall_rules WHERE id = ?;
-- name: CountFirewallRules :one
SELECT count(*) FROM firewall_rules;
-- name: CreateFirewallRule :one
INSERT INTO firewall_rules (id, port, port_end, protocol, sources, rate_per_minute, comment, enabled) VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'firewall_rules'), ?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: UpdateFirewallRule :exec
UPDATE firewall_rules SET port = ?, port_end = ?, protocol = ?, sources = ?, rate_per_minute = ?, comment = ?, enabled = ? WHERE id = ?;
-- name: DeleteFirewallRule :exec
DELETE FROM firewall_rules WHERE id = ?;
