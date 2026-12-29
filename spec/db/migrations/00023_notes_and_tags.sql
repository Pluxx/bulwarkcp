-- +goose Up
-- A note and tags for a site or stack, shared by everyone who may see it. Favourites belong to one person.
CREATE TABLE site_notes (
    site_id INTEGER PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    note TEXT NOT NULL,
    tags TEXT NOT NULL -- separated by spaces
) STRICT;
CREATE TABLE stack_notes (
    stack_id INTEGER PRIMARY KEY REFERENCES stacks (id) ON DELETE CASCADE,
    note TEXT NOT NULL,
    tags TEXT NOT NULL
) STRICT;
CREATE TABLE site_favourites (
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, site_id)
) STRICT;
CREATE TABLE stack_favourites (
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    stack_id INTEGER NOT NULL REFERENCES stacks (id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, stack_id)
) STRICT;
-- What a release of a Git deploy was made from. The author's email address is not kept.
CREATE TABLE git_releases (
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    release_id TEXT NOT NULL,
    commit_id TEXT NOT NULL,
    subject TEXT NOT NULL, -- untrusted text of the repository, only ever shown
    author TEXT NOT NULL,  -- the same
    PRIMARY KEY (site_id, release_id)
) STRICT;

-- +goose Down
DROP TABLE git_releases;
DROP TABLE stack_favourites;
DROP TABLE site_favourites;
DROP TABLE stack_notes;
DROP TABLE site_notes;
