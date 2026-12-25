-- +goose Up
-- Times are Unix seconds. Columns ending in _enc are sealed by internal/secrets.
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL) STRICT;

CREATE TABLE users (
    id INTEGER PRIMARY KEY AUTOINCREMENT, -- grants, invitations and the audit log name IDs: never reuse one
    email TEXT NOT NULL UNIQUE COLLATE NOCASE,
    name TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'developer', 'viewer')),
    password_hash TEXT NOT NULL,
    totp_enc BLOB,
    totp_enabled INTEGER NOT NULL DEFAULT 0,
    totp_last_step INTEGER NOT NULL DEFAULT 0,
    failed_logins INTEGER NOT NULL DEFAULT 0,
    locked_until INTEGER NOT NULL DEFAULT 0,
    disabled INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE passkeys (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    credential_id BLOB NOT NULL UNIQUE,
    credential TEXT NOT NULL,
    name TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE recovery_codes (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    hash BLOB NOT NULL
) STRICT;

CREATE TABLE sessions (
    id INTEGER PRIMARY KEY,
    token_hash BLOB NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    state TEXT NOT NULL CHECK (state IN ('second_factor', 'enroll', 'full')),
    csrf TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    seen_at INTEGER NOT NULL,
    reauth_at INTEGER NOT NULL DEFAULT 0,
    failures INTEGER NOT NULL DEFAULT 0,
    ip TEXT NOT NULL,
    user_agent TEXT NOT NULL
) STRICT;

CREATE TABLE invites (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash BLOB NOT NULL UNIQUE,
    email TEXT NOT NULL,
    role TEXT NOT NULL,
    site_ids TEXT NOT NULL DEFAULT '[]',
    expires_at INTEGER NOT NULL
) STRICT;

CREATE TABLE api_tokens (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    agent_id INTEGER REFERENCES ai_agents (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    token_hash BLOB NOT NULL UNIQUE,
    read_only INTEGER NOT NULL DEFAULT 1,
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE sites (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    config TEXT NOT NULL,            -- api.SiteConfig as JSON, the desired state
    state TEXT NOT NULL CHECK (state IN ('pending', 'active', 'suspended', 'failed', 'trashed')),
    last_error TEXT NOT NULL DEFAULT '',
    certificate_id INTEGER REFERENCES certificates (id) ON DELETE SET NULL,
    parent_id INTEGER REFERENCES sites (id) ON DELETE SET NULL, -- staging copy of
    app TEXT NOT NULL DEFAULT '',    -- installed by the panel, an ID of internal/apps
    disk_bytes INTEGER NOT NULL DEFAULT 0,
    trash_id TEXT NOT NULL DEFAULT '',
    trashed_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE site_domains (domain TEXT PRIMARY KEY, site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE) STRICT;
CREATE TABLE site_grants (
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, site_id)
) STRICT;
CREATE TABLE site_env (
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    value_enc BLOB NOT NULL,
    PRIMARY KEY (site_id, name)
) STRICT;
CREATE TABLE site_logins (
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    username TEXT NOT NULL,
    hash TEXT NOT NULL,
    PRIMARY KEY (site_id, username)
) STRICT;
CREATE TABLE ssh_keys (
    id INTEGER PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    public_key TEXT NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;
CREATE TABLE git_deploys (
    site_id INTEGER PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    repository TEXT NOT NULL,
    ref TEXT NOT NULL,
    build TEXT NOT NULL DEFAULT '[]',
    shared TEXT NOT NULL DEFAULT '[]',
    keep INTEGER NOT NULL DEFAULT 5,
    webhook_enc BLOB NOT NULL,
    last_commit TEXT NOT NULL DEFAULT '',
    last_deploy_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE databases (
    id INTEGER PRIMARY KEY,
    site_id INTEGER REFERENCES sites (id) ON DELETE SET NULL,
    engine TEXT NOT NULL CHECK (engine IN ('mariadb', 'postgresql')),
    name TEXT NOT NULL,
    username TEXT NOT NULL,
    password_enc BLOB NOT NULL,
    size INTEGER NOT NULL DEFAULT 0,
    state TEXT NOT NULL DEFAULT 'pending',
    created_at INTEGER NOT NULL,
    UNIQUE (engine, name)
) STRICT;

CREATE TABLE dns_accounts (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    provider TEXT NOT NULL,
    credentials_enc BLOB NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;
CREATE TABLE certificates (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    domains TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('acme', 'custom')),
    challenge TEXT NOT NULL DEFAULT 'http-01',
    dns_account_id INTEGER REFERENCES dns_accounts (id) ON DELETE SET NULL,
    state TEXT NOT NULL DEFAULT 'pending',
    issuer TEXT NOT NULL DEFAULT '',
    not_before INTEGER NOT NULL DEFAULT 0,
    not_after INTEGER NOT NULL DEFAULT 0,
    renew_at INTEGER NOT NULL DEFAULT 0,
    failures INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    chain_pem TEXT NOT NULL DEFAULT '',
    key_enc BLOB,
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE cron_jobs (
    id INTEGER PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    schedule TEXT NOT NULL,
    command TEXT NOT NULL,
    timeout_s INTEGER NOT NULL DEFAULT 3600,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE stacks (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    recipe TEXT NOT NULL DEFAULT '',
    compose TEXT NOT NULL,
    fields_enc BLOB,
    env_enc BLOB,
    limits TEXT NOT NULL,
    ports TEXT NOT NULL DEFAULT '[]',
    state TEXT NOT NULL DEFAULT 'pending',
    last_error TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE firewall_rules (
    id INTEGER PRIMARY KEY,
    stack_id INTEGER REFERENCES stacks (id) ON DELETE CASCADE,
    port INTEGER NOT NULL,
    port_end INTEGER NOT NULL DEFAULT 0,
    protocol TEXT NOT NULL CHECK (protocol IN ('tcp', 'udp')),
    sources TEXT NOT NULL DEFAULT '[]',
    rate_per_minute INTEGER NOT NULL DEFAULT 0,
    comment TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1
) STRICT;

CREATE TABLE backup_targets (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    repository TEXT NOT NULL,
    password_enc BLOB NOT NULL,
    env_enc BLOB,
    created_at INTEGER NOT NULL
) STRICT;
CREATE TABLE backup_plans (
    site_id INTEGER PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL REFERENCES backup_targets (id) ON DELETE CASCADE,
    hour INTEGER NOT NULL DEFAULT 3,
    keep_daily INTEGER NOT NULL DEFAULT 7,
    keep_weekly INTEGER NOT NULL DEFAULT 4,
    keep_monthly INTEGER NOT NULL DEFAULT 6,
    enabled INTEGER NOT NULL DEFAULT 1,
    last_run_at INTEGER NOT NULL DEFAULT 0,
    last_ok_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE jobs (
    id INTEGER PRIMARY KEY,
    kind TEXT NOT NULL,
    title TEXT NOT NULL,
    args_enc BLOB NOT NULL,          -- sealed: arguments may hold secrets
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed', 'canceled')),
    lock_key TEXT NOT NULL DEFAULT '', -- jobs with the same key run one after another
    site_id INTEGER REFERENCES sites (id) ON DELETE SET NULL,
    stack_id INTEGER REFERENCES stacks (id) ON DELETE SET NULL,
    user_id INTEGER REFERENCES users (id) ON DELETE SET NULL,
    actor TEXT NOT NULL,
    error TEXT NOT NULL DEFAULT '',
    result TEXT NOT NULL DEFAULT '',
    cancel INTEGER NOT NULL DEFAULT 0,
    run_after INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    started_at INTEGER NOT NULL DEFAULT 0,
    finished_at INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX jobs_state ON jobs (state, run_after, id);
CREATE INDEX jobs_site ON jobs (site_id, id);
CREATE TABLE job_logs (
    id INTEGER PRIMARY KEY,
    job_id INTEGER NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
    line TEXT NOT NULL
) STRICT;
CREATE INDEX job_logs_job ON job_logs (job_id, id);

-- Short replay buffer of the live stream; id is the SSE Last-Event-ID.
CREATE TABLE events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    type TEXT NOT NULL,
    site_id INTEGER,
    admin_only INTEGER NOT NULL DEFAULT 0,
    data TEXT NOT NULL,
    at INTEGER NOT NULL
) STRICT;

CREATE TABLE audit (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    actor_type TEXT NOT NULL CHECK (actor_type IN ('user', 'token', 'agent', 'system')),
    actor TEXT NOT NULL,
    user_id INTEGER,
    action TEXT NOT NULL,
    target TEXT NOT NULL DEFAULT '',
    site_id INTEGER,
    detail TEXT NOT NULL DEFAULT '{}',
    ip TEXT NOT NULL DEFAULT '',
    ok INTEGER NOT NULL DEFAULT 1
) STRICT;
CREATE INDEX audit_site ON audit (site_id, id);
-- +goose StatementBegin
CREATE TRIGGER audit_append_only BEFORE UPDATE ON audit BEGIN SELECT RAISE(ABORT, 'audit entries cannot be changed'); END;
-- +goose StatementEnd

-- One row per minute: a JSON object of metric id to value, holding only the metrics that are switched on.
CREATE TABLE metrics (at INTEGER PRIMARY KEY, sample TEXT NOT NULL) STRICT;
-- Hourly traffic per site, counted from the access log. No addresses are stored.
CREATE TABLE site_traffic (
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    hour INTEGER NOT NULL,
    requests INTEGER NOT NULL DEFAULT 0, visitors INTEGER NOT NULL DEFAULT 0, bytes INTEGER NOT NULL DEFAULT 0,
    s2xx INTEGER NOT NULL DEFAULT 0, s3xx INTEGER NOT NULL DEFAULT 0, s4xx INTEGER NOT NULL DEFAULT 0, s5xx INTEGER NOT NULL DEFAULT 0,
    ms_total INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (site_id, hour)
) STRICT;
CREATE TABLE site_top_paths (
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    day INTEGER NOT NULL, path TEXT NOT NULL, requests INTEGER NOT NULL, errors INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (site_id, day, path)
) STRICT, WITHOUT ROWID;

CREATE TABLE uptime_checks (
    id INTEGER PRIMARY KEY,
    site_id INTEGER REFERENCES sites (id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    keyword TEXT NOT NULL DEFAULT '',
    interval_s INTEGER NOT NULL DEFAULT 300,
    enabled INTEGER NOT NULL DEFAULT 1,
    state TEXT NOT NULL DEFAULT 'unknown' CHECK (state IN ('unknown', 'up', 'down')),
    failures INTEGER NOT NULL DEFAULT 0,
    last_ms INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    checked_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE channels (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('email', 'webhook', 'ntfy', 'telegram', 'slack', 'discord')),
    config_enc BLOB NOT NULL,
    min_severity TEXT NOT NULL DEFAULT 'warning',
    enabled INTEGER NOT NULL DEFAULT 1,
    last_error TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE TABLE alerts (
    id INTEGER PRIMARY KEY,
    key TEXT NOT NULL,               -- one open alert per key
    severity TEXT NOT NULL CHECK (severity IN ('info', 'warning', 'critical')),
    title TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT '',
    site_id INTEGER REFERENCES sites (id) ON DELETE CASCADE,
    opened_at INTEGER NOT NULL,
    resolved_at INTEGER NOT NULL DEFAULT 0,
    notified INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE UNIQUE INDEX alerts_open ON alerts (key) WHERE resolved_at = 0;

CREATE TABLE ai_agents (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    owner_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    policy TEXT NOT NULL,
    paused INTEGER NOT NULL DEFAULT 0,
    paused_reason TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
) STRICT;
CREATE TABLE change_sets (
    id INTEGER PRIMARY KEY AUTOINCREMENT, -- an approval names the ID: never reuse one
    agent_id INTEGER REFERENCES ai_agents (id) ON DELETE CASCADE,  -- NULL: the panel's own assistant
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    tool TEXT NOT NULL,
    tier TEXT NOT NULL,
    input TEXT NOT NULL,
    hash BLOB NOT NULL,
    base BLOB NOT NULL DEFAULT x'',  -- hash of what the change was based on
    summary TEXT NOT NULL,
    diff TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    site_id INTEGER REFERENCES sites (id) ON DELETE CASCADE,
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'approved', 'rejected', 'applied', 'failed', 'expired', 'undone')),
    decided_by INTEGER,
    comment TEXT NOT NULL DEFAULT '',
    undo TEXT NOT NULL DEFAULT '',
    job_id INTEGER,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT;
CREATE TABLE tool_calls (
    id INTEGER PRIMARY KEY,
    agent_id INTEGER REFERENCES ai_agents (id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL,
    session TEXT NOT NULL,
    tool TEXT NOT NULL,
    input TEXT NOT NULL,
    outcome TEXT NOT NULL,           -- ok, denied, error, needs_approval
    at INTEGER NOT NULL
) STRICT;
CREATE INDEX tool_calls_agent ON tool_calls (agent_id, at);

CREATE TABLE ai_conversations (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    messages_enc BLOB NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;
CREATE TABLE ai_usage (
    month TEXT NOT NULL,
    user_id INTEGER NOT NULL,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (month, user_id)
) STRICT;
