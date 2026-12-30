-- +goose Up
-- A board of tasks for each workspace, see ADR 050.
ALTER TABLE coding_workspaces ADD COLUMN board INTEGER NOT NULL DEFAULT 0;
-- Where a started card stands is worked out from its console and never stored.
CREATE TABLE coding_cards (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    workspace_id INTEGER NOT NULL REFERENCES coding_workspaces (id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    text TEXT NOT NULL,
    tool TEXT NOT NULL,
    folder TEXT NOT NULL, -- below "work"
    state TEXT NOT NULL DEFAULT 'todo', -- todo, started, done
    version INTEGER NOT NULL DEFAULT 1, -- a start names the one that the person saw
    console_id INTEGER NOT NULL DEFAULT 0, -- of the last start; it can be gone
    source_id INTEGER NOT NULL DEFAULT 0, -- the connection, for the link to a pull request; it can be gone
    branch TEXT NOT NULL DEFAULT '', -- that was checked out when it was finished; the folder may have another one since
    link TEXT NOT NULL DEFAULT '', -- of the issue; empty: written here
    hidden INTEGER NOT NULL DEFAULT 0, -- 1: the issue has parts that its own page doesn't show
    cut INTEGER NOT NULL DEFAULT 0, -- 1: the issue was too long
    created_at INTEGER NOT NULL,
    started_at INTEGER NOT NULL DEFAULT 0,
    done_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX coding_cards_workspace ON coding_cards (workspace_id);
-- Repositories whose issues can become cards. They are only read.
CREATE TABLE coding_sources (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    workspace_id INTEGER NOT NULL REFERENCES coding_workspaces (id) ON DELETE CASCADE,
    kind TEXT NOT NULL, -- github, gitlab
    host TEXT NOT NULL,
    project TEXT NOT NULL,
    folder TEXT NOT NULL, -- where its cards work
    key_enc BLOB NOT NULL, -- empty: a public repository
    UNIQUE (workspace_id, host, project)
);

-- +goose Down
DROP TABLE coding_sources;
DROP TABLE coding_cards;
ALTER TABLE coding_workspaces DROP COLUMN board;
