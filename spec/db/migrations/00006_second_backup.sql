-- +goose Up
-- A second place for the backups of a site, ZIP files instead of snapshots, and targets at Google Drive and OneDrive (ADR 025).
ALTER TABLE backup_targets ADD COLUMN cloud_enc BLOB; -- sealed: the person's app, the drive and the token
ALTER TABLE backup_targets ADD COLUMN signed_out INTEGER NOT NULL DEFAULT 0; -- Google or Microsoft refused the token
ALTER TABLE backup_plans ADD COLUMN format TEXT NOT NULL DEFAULT 'snapshots' CHECK (format IN ('snapshots', 'zip'));
ALTER TABLE backup_plans ADD COLUMN zip_password_enc BLOB; -- NULL: not encrypted
ALTER TABLE backup_plans ADD COLUMN second_target_id INTEGER REFERENCES backup_targets (id) ON DELETE SET NULL;
ALTER TABLE backup_plans ADD COLUMN second_run_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE backup_plans ADD COLUMN second_ok_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE backup_plans ADD COLUMN second_stored_bytes INTEGER NOT NULL DEFAULT 0;
-- The ZIP files the panel made. It never deletes others, and each keeps the password it was made with.
CREATE TABLE backup_files (
    id INTEGER PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL REFERENCES backup_targets (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    size INTEGER NOT NULL,
    password_enc BLOB,
    created_at INTEGER NOT NULL,
    UNIQUE (target_id, name)
) STRICT;
CREATE INDEX backup_files_site ON backup_files (site_id);

-- +goose Down
DROP TABLE backup_files;
ALTER TABLE backup_plans DROP COLUMN second_stored_bytes;
ALTER TABLE backup_plans DROP COLUMN second_ok_at;
ALTER TABLE backup_plans DROP COLUMN second_run_at;
ALTER TABLE backup_plans DROP COLUMN second_target_id;
ALTER TABLE backup_plans DROP COLUMN zip_password_enc;
ALTER TABLE backup_plans DROP COLUMN format;
ALTER TABLE backup_targets DROP COLUMN signed_out;
ALTER TABLE backup_targets DROP COLUMN cloud_enc;
