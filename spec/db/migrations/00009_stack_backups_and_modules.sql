-- +goose Up
CREATE TABLE stack_backup_plans (
    stack_id INTEGER PRIMARY KEY REFERENCES stacks (id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL REFERENCES backup_targets (id) ON DELETE CASCADE,
    hour INTEGER NOT NULL DEFAULT 4,
    keep_daily INTEGER NOT NULL DEFAULT 7,
    keep_weekly INTEGER NOT NULL DEFAULT 4,
    keep_monthly INTEGER NOT NULL DEFAULT 6,
    stop INTEGER NOT NULL DEFAULT 1,
    enabled INTEGER NOT NULL DEFAULT 1,
    changed_at INTEGER NOT NULL DEFAULT 0, -- the first run after it waits for the chosen hour, because it stops the stack
    last_run_at INTEGER NOT NULL DEFAULT 0,
    last_ok_at INTEGER NOT NULL DEFAULT 0,
    stored_bytes INTEGER NOT NULL DEFAULT 0
) STRICT;

-- What a stack looked like when a snapshot was made, for restoring its settings.
CREATE TABLE stack_backups (
    snapshot TEXT NOT NULL,
    target_id INTEGER NOT NULL REFERENCES backup_targets (id) ON DELETE CASCADE,
    stack_id INTEGER NOT NULL REFERENCES stacks (id) ON DELETE CASCADE,
    reason TEXT NOT NULL DEFAULT '' CHECK (reason IN ('', 'restore', 'module')), -- empty: planned or by hand
    recipe TEXT NOT NULL,
    compose TEXT NOT NULL,
    fields_enc BLOB,
    env_enc BLOB,
    limits TEXT NOT NULL,
    ports TEXT NOT NULL,
    modules TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL,
    PRIMARY KEY (target_id, snapshot)
) STRICT;
CREATE INDEX stack_backups_stack ON stack_backups (stack_id);

ALTER TABLE stacks ADD COLUMN modules TEXT NOT NULL DEFAULT '{}'; -- by name of the module: its notes and the variables it set

CREATE TABLE modules (
    name TEXT PRIMARY KEY,
    script TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    previous TEXT NOT NULL DEFAULT '', -- the script before, as the way back
    added_at INTEGER NOT NULL
) STRICT;

-- +goose Down
DROP TABLE modules;
ALTER TABLE stacks DROP COLUMN modules;
DROP TABLE stack_backups;
DROP TABLE stack_backup_plans;
