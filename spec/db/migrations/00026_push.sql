-- +goose Up
CREATE TABLE push_subscriptions ( -- browsers that show notifications; signing out ends them
    id INTEGER PRIMARY KEY,
    session_id INTEGER NOT NULL UNIQUE REFERENCES sessions (id) ON DELETE CASCADE,
    browser BLOB NOT NULL UNIQUE, -- SHA-256 of its address, so that signing in again doesn't call it twice
    target_enc BLOB NOT NULL, -- address and keys
    text TEXT NOT NULL, -- what the notification says, in the language of that browser
    created_at INTEGER NOT NULL
) STRICT;
ALTER TABLE coding_consoles ADD COLUMN signaled_at INTEGER NOT NULL DEFAULT 0; -- when browsers last heard that it waits

-- +goose Down
ALTER TABLE coding_consoles DROP COLUMN signaled_at;
DROP TABLE push_subscriptions;
