-- +goose Up
ALTER TABLE coding_consoles ADD COLUMN task TEXT NOT NULL DEFAULT ''; -- what the agent begins with; empty after its first start

-- +goose Down
ALTER TABLE coding_consoles DROP COLUMN task;
