-- +goose Up
ALTER TABLE sites ADD COLUMN suspended INTEGER NOT NULL DEFAULT 0; -- only for a site in the trash: it comes back suspended

-- Wrong codes after the right password. Wrong passwords are in login_attempts instead of failed_logins and locked_until, which only
-- the previous version still uses.
ALTER TABLE users ADD COLUMN code_failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN codes_locked_until INTEGER NOT NULL DEFAULT 0;
-- Addresses with and without an account alike, so that a lock doesn't tell which exist.
CREATE TABLE login_attempts (
    key BLOB PRIMARY KEY,            -- keyed hash of the address
    count INTEGER NOT NULL,
    locked_until INTEGER NOT NULL,
    at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;
CREATE INDEX login_attempts_at ON login_attempts (at);

-- +goose Down
DROP TABLE login_attempts;
ALTER TABLE users DROP COLUMN codes_locked_until;
ALTER TABLE users DROP COLUMN code_failures;
ALTER TABLE sites DROP COLUMN suspended;
