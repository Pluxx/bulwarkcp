-- +goose Up
-- A second model that looks for mistakes in the projects of a workspace, see ADR 049.
CREATE TABLE coding_reviewers (
    workspace_id INTEGER PRIMARY KEY REFERENCES coding_workspaces (id) ON DELETE CASCADE,
    tool TEXT NOT NULL,
    model TEXT NOT NULL,
    key_enc BLOB NOT NULL,
    focus TEXT NOT NULL,
    minutes INTEGER NOT NULL,
    budget_usd INTEGER NOT NULL, -- for each review
    daily INTEGER NOT NULL, -- reviews a day at most
    day TEXT NOT NULL DEFAULT '', -- that runs counts
    runs INTEGER NOT NULL DEFAULT 0,
    job_id INTEGER NOT NULL DEFAULT 0, -- the last one
    job_folder TEXT NOT NULL DEFAULT ''
);
-- The newest answer for each project. The workspace can't change it.
CREATE TABLE coding_reviews (
    workspace_id INTEGER NOT NULL REFERENCES coding_workspaces (id) ON DELETE CASCADE,
    folder TEXT NOT NULL,
    tool TEXT NOT NULL,
    model TEXT NOT NULL,
    at INTEGER NOT NULL,
    seconds INTEGER NOT NULL,
    cost_cents INTEGER NOT NULL,
    files INTEGER NOT NULL,
    left_out INTEGER NOT NULL,
    cut INTEGER NOT NULL,
    findings TEXT NOT NULL, -- JSON
    PRIMARY KEY (workspace_id, folder)
);

-- +goose Down
DROP TABLE coding_reviews;
DROP TABLE coding_reviewers;
