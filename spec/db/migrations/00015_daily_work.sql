-- +goose Up
ALTER TABLE git_deploys ADD COLUMN check_path TEXT NOT NULL DEFAULT ''; -- opened after a deploy; empty: no check
ALTER TABLE git_deploys ADD COLUMN previews TEXT NOT NULL DEFAULT '';   -- api.PreviewSettings as JSON

-- A branch with a site of its own.
CREATE TABLE previews (
    site_id INTEGER PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    parent_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    branch TEXT NOT NULL,
    password_enc BLOB NOT NULL,
    pushed_at INTEGER NOT NULL,
    UNIQUE (parent_id, branch)
) STRICT;
-- A preview counts for the customers of its original: storage, limits and jobs.
DROP VIEW customer_sites;
CREATE VIEW customer_sites AS SELECT g.site_id, g.user_id FROM site_grants g JOIN customers c ON c.user_id = g.user_id
    UNION SELECT p.site_id, g.user_id FROM previews p JOIN site_grants g ON g.site_id = p.parent_id JOIN customers c ON c.user_id = g.user_id;

-- Errors of a site, equal ones counted together. The messages are masked.
CREATE TABLE site_errors (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    fingerprint TEXT NOT NULL,
    kind TEXT NOT NULL,
    level TEXT NOT NULL,
    message TEXT NOT NULL,
    place TEXT NOT NULL,
    count INTEGER NOT NULL,
    first_at INTEGER NOT NULL,
    last_at INTEGER NOT NULL,
    state TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'done', 'ignored')),
    UNIQUE (site_id, fingerprint)
) STRICT;
CREATE TABLE site_error_reads (
    site_id INTEGER PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    read_until INTEGER NOT NULL
) STRICT;

CREATE TABLE composer_projects (
    site_id INTEGER PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    folder TEXT NOT NULL DEFAULT '', -- with composer.json; empty: none found
    packages TEXT NOT NULL DEFAULT '[]', -- ops.ComposerPackage as JSON
    checked_at INTEGER NOT NULL
) STRICT;

ALTER TABLE wordpress ADD COLUMN extensions TEXT NOT NULL DEFAULT '[]'; -- ops.WordPressExtension as JSON
ALTER TABLE wordpress ADD COLUMN extensions_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE wordpress ADD COLUMN holes TEXT NOT NULL DEFAULT '[]'; -- as in known_holes
ALTER TABLE wordpress ADD COLUMN holes_at INTEGER NOT NULL DEFAULT 0;

ALTER TABLE stacks ADD COLUMN images TEXT NOT NULL DEFAULT '[]'; -- ops.ImageState as JSON
ALTER TABLE stacks ADD COLUMN images_at INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE stacks DROP COLUMN images_at;
ALTER TABLE stacks DROP COLUMN images;
ALTER TABLE wordpress DROP COLUMN holes_at;
ALTER TABLE wordpress DROP COLUMN holes;
ALTER TABLE wordpress DROP COLUMN extensions_at;
ALTER TABLE wordpress DROP COLUMN extensions;
DROP TABLE composer_projects;
DROP TABLE site_error_reads;
DROP TABLE site_errors;
DROP VIEW customer_sites;
CREATE VIEW customer_sites AS SELECT g.site_id, g.user_id FROM site_grants g JOIN customers c ON c.user_id = g.user_id;
DROP TABLE previews;
ALTER TABLE git_deploys DROP COLUMN previews;
ALTER TABLE git_deploys DROP COLUMN check_path;
