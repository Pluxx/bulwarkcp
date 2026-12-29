-- name: ListDNSRecords :many
SELECT * FROM dns_records ORDER BY domain;
-- name: GetDNSRecord :one
SELECT * FROM dns_records WHERE id = ?;
-- name: CreateDNSRecord :one
INSERT INTO dns_records (domain, dns_account_id, changed_at) VALUES (?, ?, ?) RETURNING *;
-- name: SetDNSRecord :execrows
UPDATE dns_records SET state = ?, ipv4 = ?, ipv6 = ?, last_error = ?, changed_at = ? WHERE id = ?;
-- name: DeleteDNSRecord :execrows
DELETE FROM dns_records WHERE id = ?;
-- name: DeleteAllDNSRecords :exec
DELETE FROM dns_records;
