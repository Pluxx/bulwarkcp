-- name: GetCertificate :one
SELECT * FROM certificates WHERE id = ?;
-- name: ListCertificates :many
SELECT * FROM certificates ORDER BY name;
-- name: GetCertificateByName :one
SELECT * FROM certificates WHERE name = ?;
-- name: CreateCertificate :one
INSERT INTO certificates (id, name, domains, kind, challenge, dns_account_id, renew_at, chain_pem, key_enc, created_at)
VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'certificates'), ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;
-- name: DeleteCertificate :exec
DELETE FROM certificates WHERE id = ?;
-- name: SetCertificateMethod :exec
UPDATE certificates SET challenge = ?, dns_account_id = ? WHERE id = ?;
-- name: ClaimCertificate :execrows
-- Until renew_at a pending certificate belongs to one job; after that the job is taken for lost.
UPDATE certificates SET state = 'pending', renew_at = sqlc.arg(until) WHERE id = sqlc.arg(id) AND NOT (state = 'pending' AND renew_at > sqlc.arg(now));
-- name: SetCertificateRenewAt :exec
UPDATE certificates SET renew_at = ? WHERE id = ?;
-- name: SetCertificateFiles :exec
UPDATE certificates SET chain_pem = ?, key_enc = ? WHERE id = ?;
-- name: SetCertificateInstalled :exec
UPDATE certificates SET state = 'valid', domains = ?, issuer = ?, not_before = ?, not_after = ?, renew_at = ?, failures = 0, last_error = '' WHERE id = ?;
-- name: SetCertificateFailed :exec
UPDATE certificates SET state = 'failed', last_error = ?, failures = ?, renew_at = ? WHERE id = ?;
-- name: DueCertificates :many
-- Certificates nobody uses run out. A first request is given up after a while, and many of them must not keep back renewals.
SELECT * FROM certificates c WHERE c.kind = 'acme' AND c.renew_at <= sqlc.arg(now) AND (c.not_after > 0 OR c.created_at > sqlc.arg(give_up))
  AND (c.name = sqlc.arg(panel) OR EXISTS (SELECT 1 FROM sites s WHERE s.certificate_id = c.id AND s.state <> 'trashed'))
ORDER BY c.not_after = 0, c.not_after, c.renew_at LIMIT 20;
-- name: RenewableCertificates :many
SELECT * FROM certificates WHERE kind = 'acme' AND state = 'valid' AND failures = 0 AND not_after > ? ORDER BY not_after LIMIT 500;

-- name: CreateDNSAccount :one
INSERT INTO dns_accounts (id, name, provider, credentials_enc, created_at) VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'dns_accounts'), ?, ?, ?, ?) RETURNING id;
-- name: GetDNSAccount :one
SELECT * FROM dns_accounts WHERE id = ?;
-- name: ListDNSAccounts :many
SELECT * FROM dns_accounts ORDER BY name;
-- name: CountDNSAccountUses :one
SELECT count(*) FROM certificates WHERE dns_account_id = ?;
-- name: CountDNSRecordsOfAccount :one
SELECT count(*) FROM dns_records WHERE dns_account_id = ?;
-- name: DeleteDNSAccount :execrows
DELETE FROM dns_accounts WHERE id = ?;
