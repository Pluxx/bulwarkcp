-- +goose Up
-- What people add to single backups of a site: a short note, and that retention must never remove it.
CREATE TABLE backup_marks (
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL REFERENCES backup_targets (id) ON DELETE CASCADE,
    backup_id TEXT NOT NULL, -- of the snapshot, or the SHA-256 of a ZIP
    note TEXT NOT NULL DEFAULT '',
    keep INTEGER NOT NULL DEFAULT 0, -- for snapshots the tag in the repository decides
    PRIMARY KEY (site_id, target_id, backup_id)
);

-- +goose Down
DROP TABLE backup_marks;
