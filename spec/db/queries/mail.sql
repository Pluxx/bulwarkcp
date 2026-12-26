-- The mail provider that sites may send through.
-- name: GetMailRelay :one
SELECT * FROM mail_relay WHERE id = 1;
-- name: SetMailRelay :exec
INSERT INTO mail_relay (id, host, port, security, username, password_enc, sender, hourly_limit) VALUES (1, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET host = excluded.host, port = excluded.port, security = excluded.security, username = excluded.username,
  password_enc = excluded.password_enc, sender = excluded.sender, hourly_limit = excluded.hourly_limit;
-- What a site was last told to send as, and the last try, under mail-names:<site>.
-- name: DeleteMailNote :exec
DELETE FROM settings WHERE key = ?;
-- Developers and customers reach only their sites, and can change the names of those.
-- name: CountRestrictedEditors :one
SELECT count(*) FROM site_grants g JOIN users u ON u.id = g.user_id
WHERE g.site_id = ? AND (u.role = 'developer' OR EXISTS (SELECT 1 FROM customers c WHERE c.user_id = u.id));
