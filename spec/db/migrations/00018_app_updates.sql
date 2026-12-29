-- +goose Up
ALTER TABLE stacks ADD COLUMN auto_update INTEGER NOT NULL DEFAULT 0;
ALTER TABLE stacks ADD COLUMN auto_update_hour INTEGER NOT NULL DEFAULT 5;
ALTER TABLE stacks ADD COLUMN auto_update_at INTEGER NOT NULL DEFAULT 0; -- the last look, or when it was switched on
ALTER TABLE stacks ADD COLUMN failed_update TEXT NOT NULL DEFAULT ''; -- recipes.Update.Images that didn't work, so only people try it again

-- +goose Down
ALTER TABLE stacks DROP COLUMN failed_update;
ALTER TABLE stacks DROP COLUMN auto_update_at;
ALTER TABLE stacks DROP COLUMN auto_update_hour;
ALTER TABLE stacks DROP COLUMN auto_update;
