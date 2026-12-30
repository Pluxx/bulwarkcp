-- +goose Up
ALTER TABLE ssh_keys ADD COLUMN commands INTEGER NOT NULL DEFAULT 0; -- a key for a shell that also runs single commands

-- +goose Down
ALTER TABLE ssh_keys DROP COLUMN commands;
