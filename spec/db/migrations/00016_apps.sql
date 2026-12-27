-- +goose Up
-- An app in containers: a stack that runs it and a proxy site with its domain, see ADR 41. A Git source is in git_deploys.
CREATE TABLE apps (
    site_id INTEGER PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    stack_id INTEGER NOT NULL UNIQUE REFERENCES stacks (id) ON DELETE CASCADE,
    config TEXT NOT NULL,                  -- api.AppConfig as JSON
    env_enc BLOB,                          -- variables of people, []ops.Env
    registry_enc BLOB,                     -- password of the registry
    database_enc BLOB,                     -- password of its PostgreSQL
    database_ready INTEGER NOT NULL DEFAULT 0, -- it was healthy once: from then on nothing empties it by itself
    database_doomed INTEGER NOT NULL DEFAULT 0, -- an admin confirmed its deletion, which isn't finished yet
    release INTEGER NOT NULL DEFAULT 0,    -- the one that runs
    slot INTEGER NOT NULL DEFAULT 0 CHECK (slot IN (0, 1)), -- which of its two ports nginx uses
    next_release INTEGER NOT NULL DEFAULT 1, -- numbers are used once
    created_at INTEGER NOT NULL
) STRICT;
CREATE TABLE app_releases (
    site_id INTEGER NOT NULL REFERENCES apps (site_id) ON DELETE CASCADE,
    number INTEGER NOT NULL,
    image_number INTEGER NOT NULL DEFAULT 0, -- release whose image this one runs: new settings alone build nothing
    state TEXT NOT NULL CHECK (state IN ('working', 'live', 'ready', 'failed')), -- ready: still on the disk
    image TEXT NOT NULL DEFAULT '',        -- as it was asked for
    digest TEXT NOT NULL DEFAULT '',       -- at the registry; a build has none
    image_id TEXT NOT NULL DEFAULT '',
    commit_id TEXT NOT NULL DEFAULT '',
    config TEXT NOT NULL,
    env_enc BLOB,
    size INTEGER NOT NULL DEFAULT 0,
    dump_size INTEGER NOT NULL DEFAULT 0,  -- of its database when a migration replaced it
    error TEXT NOT NULL DEFAULT '',
    actor TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    live_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (site_id, number)
) STRICT;

-- +goose Down
DROP TABLE app_releases;
DROP TABLE apps;
