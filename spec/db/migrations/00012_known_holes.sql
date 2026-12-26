-- +goose Up
-- Known security holes in the Composer packages of a site, from the last look. No row: not looked at, or no Composer project.
CREATE TABLE known_holes (
    site_id INTEGER PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    packages INTEGER NOT NULL, -- how many could be checked
    holes TEXT NOT NULL,       -- JSON
    checked_at INTEGER NOT NULL
) STRICT;

-- +goose Down
DROP TABLE known_holes;
