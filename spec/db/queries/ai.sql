-- name: ListAgents :many
SELECT sqlc.embed(ai_agents), users.email, (SELECT count(*) FROM tool_calls WHERE agent_id = ai_agents.id AND at > sqlc.arg(since)) AS calls,
  CAST(coalesce((SELECT CASE c.client_name WHEN '' THEN c.client_id ELSE c.client_name END FROM agent_connections c WHERE c.agent_id = ai_agents.id AND c.expires_at > sqlc.arg(now)), '') AS TEXT) AS app,
  (SELECT count(*) FROM api_tokens t WHERE t.agent_id = ai_agents.id AND t.expires_at > sqlc.arg(now)) AS tokens
FROM ai_agents JOIN users ON users.id = ai_agents.owner_id ORDER BY ai_agents.name LIMIT 200;
-- name: GetAgent :one
SELECT * FROM ai_agents WHERE id = ?;
-- name: CreateAgent :one
INSERT INTO ai_agents (name, owner_id, policy, created_at) VALUES (?, ?, ?, ?) RETURNING id;
-- name: UpdateAgent :execrows
UPDATE ai_agents SET name = ?, policy = ? WHERE id = ?;
-- name: ListAgentPolicies :many
SELECT id, policy FROM ai_agents;
-- name: SetAgentPolicy :exec
UPDATE ai_agents SET policy = ? WHERE id = ?;
-- name: DeleteAgent :execrows
DELETE FROM ai_agents WHERE id = ?;
-- name: SetAgentPaused :execrows
UPDATE ai_agents SET paused = ?, paused_reason = ? WHERE id = ?;
-- name: PauseAgents :exec
UPDATE ai_agents SET paused = 1, paused_reason = sqlc.arg(reason) WHERE paused = 0 AND (sqlc.narg(agent_id) IS NULL OR id = sqlc.narg(agent_id));
-- name: DeleteAgentTokens :exec
DELETE FROM api_tokens WHERE agent_id IS NOT NULL AND (sqlc.narg(agent_id) IS NULL OR agent_id = sqlc.narg(agent_id));

-- name: DeleteAgentConnections :exec
DELETE FROM agent_connections WHERE sqlc.narg(agent_id) IS NULL OR agent_id = sqlc.narg(agent_id);
-- name: DeleteConnectionsOfUser :exec
DELETE FROM agent_connections WHERE user_id = ?;
-- name: CreateAgentConnection :exec
INSERT INTO agent_connections (agent_id, user_id, client_id, client_name, redirect_uri, resource, challenge, code_hash, code_expires_at, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
-- name: UseConnectionCode :one
UPDATE agent_connections SET code_hash = x'' WHERE code_hash = ? AND length(code_hash) > 0 RETURNING *;
-- name: UseConnectionRefresh :one
UPDATE agent_connections SET used_refresh_hash = refresh_hash, refresh_hash = x'' WHERE refresh_hash = ? AND length(refresh_hash) > 0 RETURNING *;
-- name: ConnectionByUsedRefresh :one
SELECT * FROM agent_connections WHERE used_refresh_hash = ? AND length(used_refresh_hash) > 0;
-- name: SetConnectionRefresh :execrows
-- The challenge is new for every connection, so an app that was replaced meanwhile gets nothing.
UPDATE agent_connections SET refresh_hash = ?, expires_at = ? WHERE agent_id = ? AND challenge = ?;
-- name: DeleteOldConnections :exec
DELETE FROM agent_connections WHERE max(expires_at, code_expires_at) <= CAST(sqlc.arg(now) AS INTEGER);
-- name: GrantAgent :exec
INSERT INTO agent_grants (agent_id, tool, site_id, granted_by, expires_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (agent_id, tool, site_id) DO UPDATE SET granted_by = excluded.granted_by, expires_at = excluded.expires_at;
-- name: CountAgentGrants :one
SELECT count(*) FROM agent_grants WHERE agent_id = ? AND tool = ? AND site_id = ? AND expires_at > ?;
-- name: DeleteAgentGrants :exec
DELETE FROM agent_grants WHERE sqlc.narg(agent_id) IS NULL OR agent_id = sqlc.narg(agent_id);
-- name: DeleteOldAgentAccess :exec
DELETE FROM agent_grants WHERE expires_at <= ?;

-- name: AddToolCall :one
INSERT INTO tool_calls (agent_id, user_id, session, tool, input, outcome, at) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: SetToolCallOutcome :exec
UPDATE tool_calls SET outcome = ? WHERE id = ?;
-- name: CountToolCalls :one
SELECT count(*) FROM tool_calls WHERE agent_id = ? AND at > ?;
-- name: CountDeniedToolCalls :one
SELECT count(*) FROM tool_calls WHERE agent_id = ? AND at > ? AND outcome = 'denied';
-- name: ListToolCalls :many
SELECT sqlc.embed(tool_calls), coalesce(ai_agents.name, '') AS agent FROM tool_calls LEFT JOIN ai_agents ON ai_agents.id = tool_calls.agent_id
WHERE (sqlc.narg(agent_id) IS NULL OR tool_calls.agent_id = sqlc.narg(agent_id)) AND (sqlc.narg(before) IS NULL OR tool_calls.id < sqlc.narg(before))
ORDER BY tool_calls.id DESC LIMIT 100;
-- name: DeleteOldToolCalls :exec
DELETE FROM tool_calls WHERE at < ?;

-- name: CreateChangeSet :one
INSERT INTO change_sets (agent_id, user_id, tool, tier, input, hash, base, summary, diff, reason, site_id, undo, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: CountChangeSets :one
SELECT count(*) FROM change_sets WHERE agent_id = ? AND created_at > ?;
-- name: CountPendingChangeSets :one
SELECT count(*) AS total, CAST(coalesce(sum(agent_id IS NULL), 0) AS INTEGER) AS assistant FROM change_sets WHERE user_id = ? AND state = 'pending' AND expires_at > ?;
-- name: GetChangeSet :one
SELECT sqlc.embed(change_sets), coalesce(ai_agents.name, '') AS agent, coalesce(jobs.state, '') AS job_state, coalesce(jobs.error, '') AS job_error
FROM change_sets LEFT JOIN ai_agents ON ai_agents.id = change_sets.agent_id LEFT JOIN jobs ON jobs.id = change_sets.job_id WHERE change_sets.id = ?;
-- name: ListChangeSets :many
SELECT sqlc.embed(change_sets), coalesce(ai_agents.name, '') AS agent, coalesce(jobs.state, '') AS job_state, coalesce(jobs.error, '') AS job_error
FROM change_sets LEFT JOIN ai_agents ON ai_agents.id = change_sets.agent_id LEFT JOIN jobs ON jobs.id = change_sets.job_id
WHERE (sqlc.arg(all_sites) = 1 OR (change_sets.site_id IS NULL AND change_sets.user_id = sqlc.arg(user_id)) OR change_sets.site_id IN (SELECT g.site_id FROM site_grants g WHERE g.user_id = sqlc.arg(user_id)))
  AND (sqlc.narg(state) IS NULL OR change_sets.state = sqlc.narg(state))
ORDER BY change_sets.id DESC LIMIT 50;
-- name: ClaimChangeSet :execrows
UPDATE change_sets SET state = 'approved', decided_by = ?, comment = ? WHERE id = ? AND state = 'pending' AND expires_at > ? AND hash = ?;
-- name: RejectChangeSet :execrows
UPDATE change_sets SET state = 'rejected', decided_by = ?, comment = ? WHERE id = ? AND state = 'pending';
-- name: FinishChangeSet :exec
UPDATE change_sets SET state = ?, comment = ?, undo = ?, job_id = ? WHERE id = ? AND state = 'approved';
-- name: MoveChangeSet :execrows
UPDATE change_sets SET state = sqlc.arg(next) WHERE id = sqlc.arg(id) AND state = sqlc.arg(current);
-- name: CancelAgentChangeSets :exec
UPDATE change_sets SET state = 'rejected', comment = sqlc.arg(comment)
WHERE agent_id IS NOT NULL AND state = 'pending' AND (sqlc.narg(agent_id) IS NULL OR agent_id = sqlc.narg(agent_id));
-- name: OpenJobsOfAgents :many
SELECT * FROM jobs
WHERE state IN ('queued', 'running') AND id IN (SELECT c.job_id FROM change_sets c WHERE c.agent_id IS NOT NULL AND (sqlc.narg(agent_id) IS NULL OR c.agent_id = sqlc.narg(agent_id)))
ORDER BY id;
-- name: ExpireChangeSets :exec
UPDATE change_sets SET state = 'expired' WHERE state = 'pending' AND expires_at <= ?;
-- name: FailStuckChangeSets :exec
UPDATE change_sets SET state = 'failed', comment = 'The panel stopped while this was being applied. Check the jobs before you repeat it.'
WHERE state = 'approved' AND expires_at < ?;
-- name: DeleteOldChangeSets :exec
DELETE FROM change_sets WHERE created_at < ?;

-- name: ListConversations :many
SELECT id, title, updated_at, provider FROM ai_conversations WHERE user_id = ? ORDER BY updated_at DESC, id DESC LIMIT 100;
-- name: GetConversation :one
SELECT * FROM ai_conversations WHERE id = ? AND user_id = ?;
-- name: CreateConversation :one
INSERT INTO ai_conversations (user_id, title, messages_enc, updated_at, provider) VALUES (?, ?, ?, ?, ?) RETURNING id;
-- name: SaveConversation :execrows
UPDATE ai_conversations SET messages_enc = ?, updated_at = ? WHERE id = ? AND user_id = ?;
-- name: DeleteConversation :execrows
DELETE FROM ai_conversations WHERE id = ? AND user_id = ?;
-- name: DeleteAllConversations :execrows
DELETE FROM ai_conversations;
-- name: DeleteOldConversations :exec
DELETE FROM ai_conversations WHERE updated_at < ?;

-- name: AddAiUsage :exec
INSERT INTO ai_usage (month, user_id, input_tokens, output_tokens, cost_micro) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (month, user_id) DO UPDATE SET input_tokens = input_tokens + excluded.input_tokens, output_tokens = output_tokens + excluded.output_tokens,
  cost_micro = cost_micro + excluded.cost_micro;
-- name: AiUsed :one
SELECT CAST(coalesce(sum(input_tokens + output_tokens), 0) AS INTEGER) AS tokens, CAST(coalesce(sum(cost_micro), 0) AS INTEGER) AS cost FROM ai_usage WHERE month = ?;
-- name: AiCostBy :one
SELECT CAST(coalesce(sum(cost_micro), 0) AS INTEGER) FROM ai_usage WHERE month = ? AND user_id = ?;
-- name: DeleteOldAiUsage :exec
DELETE FROM ai_usage WHERE month < ?;
-- name: NextChangeSet :one
SELECT id FROM change_sets WHERE user_id = ? AND state = 'pending' AND expires_at > ? ORDER BY expires_at, id LIMIT 1;

-- name: ListAiProviders :many
SELECT * FROM ai_providers ORDER BY id;
-- name: SaveAiProvider :exec
INSERT INTO ai_providers (id, name, key_enc, region) VALUES (?, ?, ?, ?) ON CONFLICT (id) DO UPDATE SET name = excluded.name, key_enc = excluded.key_enc, region = excluded.region;
-- name: DeleteAiProvider :exec
DELETE FROM ai_providers WHERE id = ?;
-- name: DeleteAiProviders :exec
DELETE FROM ai_providers;
-- name: ListAiConsents :many
SELECT * FROM ai_consents ORDER BY provider, purpose;
-- name: GiveAiConsent :exec
INSERT INTO ai_consents (provider, purpose, place, at) VALUES (?, ?, ?, ?)
ON CONFLICT (provider, purpose) DO UPDATE SET at = CASE place WHEN excluded.place THEN at ELSE excluded.at END, place = excluded.place;
-- name: WithdrawAiConsent :exec
DELETE FROM ai_consents WHERE provider = ? AND purpose = ?;
-- name: WithdrawAiConsents :exec
DELETE FROM ai_consents WHERE sqlc.narg(provider) IS NULL OR provider = sqlc.narg(provider);
-- name: DeleteAiSettings :exec
DELETE FROM settings WHERE key LIKE 'ai.%' OR key LIKE 'logcheck.ai%';
-- name: RejectOpenChangeSets :exec
UPDATE change_sets SET state = 'rejected', comment = 'The panel was restored from a backup.' WHERE state IN ('pending', 'approved');
