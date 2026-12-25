-- +goose Up
-- What is known about the WordPress of a site.
CREATE TABLE wordpress (
    site_id INTEGER PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    version TEXT NOT NULL DEFAULT '',
    updates TEXT NOT NULL DEFAULT '[]', -- ops.WordPressUpdate as JSON
    auto_update INTEGER NOT NULL DEFAULT 0,
    tried_at INTEGER NOT NULL DEFAULT 0,
    checked_at INTEGER NOT NULL DEFAULT 0 -- the last look that worked
) STRICT;
