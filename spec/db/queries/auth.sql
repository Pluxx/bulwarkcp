-- name: CountUsers :one
SELECT count(*) FROM users;
-- name: CreateUser :one
INSERT INTO users (email, name, role, password_hash, created_at) VALUES (?, ?, ?, ?, ?) RETURNING *;
-- name: GetUser :one
SELECT * FROM users WHERE id = ?;
-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = ?;
-- name: ListUsers :many
SELECT * FROM users ORDER BY email;
-- name: SetEmailMinutes :exec
UPDATE users SET email_minutes = ? WHERE id = ?;
-- name: UpdateUserAccess :exec
UPDATE users SET role = ?, disabled = ? WHERE id = ?;
-- name: CountActiveOwners :one
SELECT count(*) FROM users WHERE role = 'owner' AND disabled = 0;
-- name: DeleteUser :exec
DELETE FROM users WHERE id = ?;
-- name: SetPasswordHash :exec
UPDATE users SET password_hash = ? WHERE id = ?;
-- name: AddLoginAddress :exec
INSERT OR IGNORE INTO login_attempts (key, count, locked_until, at) VALUES (?, 0, 0, ?);
-- name: LastLoginAttempt :one
SELECT at FROM login_attempts WHERE key = ?;
-- Counts an attempt before it is checked, in one statement, so parallel guesses can't slip past the lock. No row: locked.
-- name: CountLoginAttempt :one
UPDATE login_attempts SET count = count + 1, at = sqlc.arg(now),
    locked_until = CASE WHEN count + 1 >= sqlc.arg(free) THEN CAST(sqlc.arg(now) AS INTEGER) + min(CAST(sqlc.arg(longest) AS INTEGER), 60 << min(count + 1 - sqlc.arg(free), 10)) ELSE 0 END
WHERE key = sqlc.arg(key) AND locked_until <= sqlc.arg(now) RETURNING count;
-- Takes a correct attempt back, unless another one was counted since. With its time: a count that is kept longer than others would tell
-- that somebody signed in.
-- name: TakeBackLoginAttempt :exec
UPDATE login_attempts SET count = count - 1, locked_until = 0, at = ? WHERE key = ? AND count = ?;
-- name: ClearLoginAttempts :exec
DELETE FROM login_attempts WHERE key = ?;
-- name: DeleteOldLoginAttempts :exec
DELETE FROM login_attempts WHERE at < ?;
-- name: LimitLoginAttempts :exec
DELETE FROM login_attempts WHERE key IN (
    SELECT o.key FROM (SELECT a.key, a.at, a.locked_until > CAST(sqlc.arg(now) AS INTEGER) AS locked FROM login_attempts a) o ORDER BY o.locked, o.at LIMIT max(0, (SELECT count(*) FROM login_attempts) - CAST(sqlc.arg(keep) AS INTEGER)));
-- Like CountLoginAttempt, but from "many" on the lock doubles up to "longest".
-- name: CountCodeAttempt :one
UPDATE users SET code_failures = code_failures + 1,
    codes_locked_until = CAST(sqlc.arg(now) AS INTEGER) + CASE WHEN code_failures + 1 < sqlc.arg(free) THEN 0
        WHEN code_failures + 1 < sqlc.arg(many) THEN min(900, 60 << (code_failures + 1 - sqlc.arg(free)))
        ELSE min(CAST(sqlc.arg(longest) AS INTEGER), 1800 << min(code_failures + 1 - sqlc.arg(many), 10)) END
WHERE id = sqlc.arg(id) AND codes_locked_until <= sqlc.arg(now) RETURNING code_failures;
-- name: ClearCodeFailures :exec
UPDATE users SET code_failures = 0, codes_locked_until = 0 WHERE id = ?;
-- Only the secret whose code was checked: another setup may have replaced it meanwhile.
-- name: EnableTotp :execrows
UPDATE users SET totp_enabled = 1 WHERE id = ? AND totp_enabled = 0 AND totp_enc = ?;
-- name: SetTotp :execrows
UPDATE users SET totp_enc = ?, totp_last_step = 0 WHERE id = ? AND totp_enabled = 0;
-- name: RemoveTotp :exec
UPDATE users SET totp_enc = NULL, totp_enabled = 0, totp_last_step = 0 WHERE id = ?;
-- name: UseTotpStep :execrows
UPDATE users SET totp_last_step = sqlc.arg(step) WHERE id = sqlc.arg(id) AND totp_last_step < sqlc.arg(step);

-- name: CreatePasskey :one
INSERT INTO passkeys (user_id, credential_id, credential, name, created_at) VALUES (?, ?, ?, ?, ?) RETURNING *;
-- name: ListPasskeys :many
SELECT * FROM passkeys WHERE user_id = ? ORDER BY id;
-- name: CountPasskeys :one
SELECT count(*) FROM passkeys WHERE user_id = ?;
-- name: UsersWithPasskeysOnly :many
SELECT name FROM users WHERE totp_enabled = 0 AND EXISTS (SELECT 1 FROM passkeys WHERE user_id = users.id) ORDER BY name;
-- name: UpdatePasskey :exec
UPDATE passkeys SET credential = ?, last_used_at = ? WHERE credential_id = ?;
-- name: DeletePasskey :execrows
DELETE FROM passkeys WHERE id = ? AND user_id = ?;
-- name: DeletePasskeysOfUser :exec
DELETE FROM passkeys WHERE user_id = ?;

-- name: AddRecoveryCode :exec
INSERT INTO recovery_codes (user_id, hash) VALUES (?, ?);
-- name: DeleteRecoveryCodes :exec
DELETE FROM recovery_codes WHERE user_id = ?;
-- name: UseRecoveryCode :execrows
DELETE FROM recovery_codes WHERE user_id = ? AND hash = ?;

-- name: CreateSession :one
INSERT INTO sessions (token_hash, user_id, state, csrf, created_at, seen_at, reauth_at, ip, user_agent)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;
-- name: GetSession :one
SELECT sqlc.embed(sessions), sqlc.embed(users) FROM sessions JOIN users ON users.id = sessions.user_id WHERE token_hash = ?;
-- name: TouchSession :exec
UPDATE sessions SET seen_at = ?, ip = ? WHERE id = ?;
-- name: SetSessionReauth :exec
UPDATE sessions SET reauth_at = ? WHERE id = ?;
-- name: GetSessionByID :one
SELECT sqlc.embed(sessions), sqlc.embed(users) FROM sessions JOIN users ON users.id = sessions.user_id WHERE sessions.id = ?;
-- name: CountSessionAttempt :one
UPDATE sessions SET failures = failures + 1 WHERE id = ? RETURNING failures;
-- name: ResetSessionAttempts :exec
UPDATE sessions SET failures = 0 WHERE id = ?;
-- name: ListSessions :many
SELECT * FROM sessions WHERE user_id = ? AND state = 'full' ORDER BY seen_at DESC;
-- name: DeleteSession :execrows
DELETE FROM sessions WHERE id = ? AND user_id = ?;
-- name: DeleteSessionsOfUser :exec
DELETE FROM sessions WHERE user_id = ? AND id <> ?;
-- name: DeleteOldSessions :exec
DELETE FROM sessions WHERE seen_at < ? OR created_at < ?;

-- name: CreateInvite :exec
INSERT INTO invites (token_hash, email, role, site_ids, customer, expires_at) VALUES (?, ?, ?, ?, ?, ?);
-- name: GetInvite :one
SELECT * FROM invites WHERE token_hash = ? AND expires_at > ?;
-- name: DeleteInvite :execrows
DELETE FROM invites WHERE token_hash = ?;
-- name: ListInvites :many
SELECT * FROM invites WHERE expires_at > ? ORDER BY id DESC;
-- name: RevokeInvite :execrows
DELETE FROM invites WHERE id = ?;
-- Only the command line makes owners without an address.
-- name: DeleteOwnerLinks :exec
DELETE FROM invites WHERE email = '' AND role = 'owner';
-- name: DeleteOldInvites :exec
DELETE FROM invites WHERE expires_at < ?;

-- name: CreateToken :one
INSERT INTO api_tokens (user_id, agent_id, name, token_hash, read_only, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: GetToken :one
SELECT sqlc.embed(api_tokens), sqlc.embed(users) FROM api_tokens JOIN users ON users.id = api_tokens.user_id
WHERE token_hash = ? AND expires_at > ?;
-- name: GetTokenByID :one
SELECT sqlc.embed(api_tokens), sqlc.embed(users) FROM api_tokens JOIN users ON users.id = api_tokens.user_id
WHERE api_tokens.id = ? AND expires_at > ?;
-- name: TouchToken :exec
UPDATE api_tokens SET last_used_at = ? WHERE id = ?;
-- name: ListTokens :many
SELECT * FROM api_tokens WHERE user_id = ? AND agent_id IS NULL ORDER BY id DESC;
-- name: DeleteToken :execrows
DELETE FROM api_tokens WHERE id = ? AND user_id = ?;

-- Tokens of AI agents too, when all is true.
-- name: DeleteTokensOfUser :exec
DELETE FROM api_tokens WHERE user_id = sqlc.arg(user_id) AND (agent_id IS NULL OR CAST(sqlc.arg(all) AS INTEGER) = 1);

-- name: ListGrants :many
SELECT site_id FROM site_grants WHERE user_id = ? ORDER BY site_id;
-- name: AddGrant :exec
INSERT OR IGNORE INTO site_grants (user_id, site_id) SELECT sqlc.arg(user_id), id FROM sites WHERE id = sqlc.arg(site_id);
-- name: DeleteGrants :exec
DELETE FROM site_grants WHERE user_id = ?;

-- name: GetCustomer :one
SELECT * FROM customers WHERE user_id = ?;
-- name: SetCustomer :exec
INSERT INTO customers (user_id, max_sites, max_databases, disk_mb, memory_mb, cpu_percent, shell) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (user_id) DO UPDATE SET max_sites = excluded.max_sites, max_databases = excluded.max_databases, disk_mb = excluded.disk_mb,
    memory_mb = excluded.memory_mb, cpu_percent = excluded.cpu_percent, shell = excluded.shell;
-- name: DeleteCustomer :exec
DELETE FROM customers WHERE user_id = ?;
-- name: CustomerUsage :one
-- Previews take storage. Their number has a limit of its own.
WITH granted AS (SELECT site_id FROM site_grants WHERE user_id = sqlc.arg(user_id)),
    own AS (SELECT site_id FROM granted UNION SELECT site_id FROM previews WHERE parent_id IN (SELECT site_id FROM granted))
SELECT (SELECT count(*) FROM granted) AS sites,
    (SELECT count(*) FROM databases WHERE site_id IN (SELECT site_id FROM granted)) AS databases,
    CAST((SELECT coalesce(sum(disk_bytes), 0) FROM sites WHERE id IN (SELECT site_id FROM own))
    + (SELECT coalesce(sum(size), 0) FROM databases WHERE site_id IN (SELECT site_id FROM own))
    -- The limit of a page cache is reserved. What it holds is not in disk_bytes.
    + (SELECT coalesce(sum(json_extract(config, '$.page_cache.disk_mb')), 0) * 1048576 FROM sites
        WHERE id IN (SELECT site_id FROM own) AND json_extract(config, '$.page_cache.enabled')) AS INTEGER) AS live_bytes,
    CAST((SELECT coalesce(sum(stored_bytes + second_stored_bytes), 0) FROM backup_plans WHERE site_id IN (SELECT site_id FROM own))
    + (SELECT coalesce(sum(backup_files.size), 0) FROM backup_files JOIN backup_plans ON backup_plans.site_id = backup_files.site_id
        AND backup_files.target_id IN (backup_plans.target_id, backup_plans.second_target_id)
        WHERE backup_files.site_id IN (SELECT site_id FROM own)) AS INTEGER) AS backup_bytes;
-- name: LimitedCustomers :many
SELECT customers.user_id, customers.disk_mb, users.name FROM customers JOIN users ON users.id = customers.user_id WHERE customers.disk_mb > 0;
-- name: SetPausedSites :exec
UPDATE customers SET paused_sites = ? WHERE user_id = ?;
-- name: IsCustomerSite :one
SELECT count(*) FROM customer_sites WHERE site_id = ?;
-- With previews.
-- name: SitesOfCustomer :many
SELECT sites.* FROM sites JOIN customer_sites ON customer_sites.site_id = sites.id WHERE customer_sites.user_id = ? ORDER BY sites.id;
-- name: CustomersOfSite :many
SELECT customers.* FROM customers JOIN customer_sites ON customer_sites.user_id = customers.user_id WHERE customer_sites.site_id = ?;
-- name: RetireName :exec
INSERT OR IGNORE INTO retired_names (name) VALUES (?);
-- name: IsRetiredName :one
SELECT count(*) FROM retired_names WHERE name = ?;
-- name: DeleteAllTokens :exec
DELETE FROM api_tokens;
-- name: DeleteAllConnections :exec
DELETE FROM agent_connections;
