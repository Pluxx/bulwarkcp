-- +goose Up
-- Coding agents, see ADR 044. IDs are part of the names of units, so none is used twice.
CREATE TABLE coding_workspaces (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    state TEXT NOT NULL DEFAULT 'pending', -- pending, ready, failed, deleting
    last_error TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE TABLE coding_consoles (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    workspace_id INTEGER NOT NULL REFERENCES coding_workspaces (id) ON DELETE CASCADE,
    tool TEXT NOT NULL,
    folder TEXT NOT NULL, -- below "work"
    sleep_minutes INTEGER NOT NULL,
    started INTEGER NOT NULL DEFAULT 0, -- 1: it ran before, so it goes on with its last conversation
    created_at INTEGER NOT NULL,
    UNIQUE (workspace_id, tool, folder) -- two would take up the same conversation
);

-- +goose Down
DROP TABLE coding_consoles;
DROP TABLE coding_workspaces;
