-- +goose Up
-- What a browser wants to hear about.
ALTER TABLE push_subscriptions ADD COLUMN agents INTEGER NOT NULL DEFAULT 1;
ALTER TABLE push_subscriptions ADD COLUMN alerts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE push_subscriptions ADD COLUMN jobs INTEGER NOT NULL DEFAULT 0; -- those that its person started
ALTER TABLE push_subscriptions ADD COLUMN done_text TEXT NOT NULL DEFAULT '';
ALTER TABLE push_subscriptions ADD COLUMN failed_text TEXT NOT NULL DEFAULT '';
ALTER TABLE alerts ADD COLUMN push_at INTEGER NOT NULL DEFAULT 0; -- since when browsers should hear of it; 0: they did
ALTER TABLE jobs ADD COLUMN pushed INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE jobs DROP COLUMN pushed;
ALTER TABLE alerts DROP COLUMN push_at;
ALTER TABLE push_subscriptions DROP COLUMN failed_text;
ALTER TABLE push_subscriptions DROP COLUMN done_text;
ALTER TABLE push_subscriptions DROP COLUMN jobs;
ALTER TABLE push_subscriptions DROP COLUMN alerts;
ALTER TABLE push_subscriptions DROP COLUMN agents;
