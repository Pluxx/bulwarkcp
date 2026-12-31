-- +goose Up
-- Whose model a reviewer uses if its tool works with any, see ADR 049. Empty for all others.
ALTER TABLE coding_reviewers ADD COLUMN provider TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE coding_reviewers DROP COLUMN provider;
