-- +goose Up
-- Google Drive and OneDrive of a person, for the file manager. Nobody else may use them, see ADR 048.
CREATE TABLE drives (
    id INTEGER PRIMARY KEY AUTOINCREMENT, -- never used twice: an open drive is remembered by its ID
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    account TEXT NOT NULL DEFAULT '', -- whose it is, as Google or Microsoft names them; for the person only
    account_enc BLOB NOT NULL, -- sealed: the person's app, the drive and the token
    signed_out INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    used_at INTEGER NOT NULL,
    UNIQUE (user_id, name)
);

-- +goose Down
DROP TABLE drives;
