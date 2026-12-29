-- +goose Up
-- Regular checks of a backup target, see ADR 42.
ALTER TABLE backup_targets ADD COLUMN check_days INTEGER NOT NULL DEFAULT 0 CHECK (check_days IN (0, 7, 30)); -- 0: only by hand
ALTER TABLE backup_targets ADD COLUMN check_next_at INTEGER NOT NULL DEFAULT 0; -- when the next scheduled one is due
ALTER TABLE backup_targets ADD COLUMN check_run_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE backup_targets ADD COLUMN check_ok_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE backup_targets ADD COLUMN check_part INTEGER NOT NULL DEFAULT 0; -- the part of the data that was read last
ALTER TABLE backup_plans ADD COLUMN tried_at INTEGER NOT NULL DEFAULT 0; -- last attempt to read a snapshot back in full
ALTER TABLE backup_plans ADD COLUMN second_tried_at INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE backup_plans DROP COLUMN second_tried_at;
ALTER TABLE backup_plans DROP COLUMN tried_at;
ALTER TABLE backup_targets DROP COLUMN check_part;
ALTER TABLE backup_targets DROP COLUMN check_ok_at;
ALTER TABLE backup_targets DROP COLUMN check_run_at;
ALTER TABLE backup_targets DROP COLUMN check_next_at;
ALTER TABLE backup_targets DROP COLUMN check_days;
