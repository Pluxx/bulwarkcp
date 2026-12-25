-- +goose Up
-- Money instead of tokens for the monthly budget: what was used so far counts at the price of Claude Opus 5.6.
ALTER TABLE ai_usage ADD COLUMN cost_micro INTEGER NOT NULL DEFAULT 0;
UPDATE ai_usage SET cost_micro = input_tokens * 4 + output_tokens * 20;

-- "Allow similar changes for an hour": one tool of one agent on one site.
CREATE TABLE agent_grants (
    agent_id INTEGER NOT NULL REFERENCES ai_agents (id) ON DELETE CASCADE,
    tool TEXT NOT NULL,
    site_id INTEGER NOT NULL DEFAULT 0, -- 0: not about a site
    granted_by INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (agent_id, tool, site_id)
) STRICT;

-- The app that an owner connected to an agent through OAuth, at most one for each agent.
CREATE TABLE agent_connections (
    agent_id INTEGER PRIMARY KEY REFERENCES ai_agents (id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    client_name TEXT NOT NULL,
    redirect_uri TEXT NOT NULL,
    resource TEXT NOT NULL,
    challenge TEXT NOT NULL,
    code_hash BLOB NOT NULL DEFAULT x'',
    code_expires_at INTEGER NOT NULL DEFAULT 0,
    refresh_hash BLOB NOT NULL DEFAULT x'',
    used_refresh_hash BLOB NOT NULL DEFAULT x'', -- the one before: whoever sends it again may have stolen it
    expires_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX agent_connections_code ON agent_connections (code_hash);
