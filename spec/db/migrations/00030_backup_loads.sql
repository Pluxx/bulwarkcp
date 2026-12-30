-- +goose Up
ALTER TABLE backup_targets ADD COLUMN check_load INTEGER NOT NULL DEFAULT 0; -- a check also loads the database dumps

-- +goose Down
ALTER TABLE backup_targets DROP COLUMN check_load;
