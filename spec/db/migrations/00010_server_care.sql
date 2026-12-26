-- +goose Up
-- One row at most.
CREATE TABLE panel_backup_plan (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    target_id INTEGER NOT NULL REFERENCES backup_targets (id) ON DELETE CASCADE,
    password_enc BLOB NOT NULL, -- not that of the target, which every admin may know
    hour INTEGER NOT NULL DEFAULT 2,
    keep_daily INTEGER NOT NULL DEFAULT 7,
    keep_weekly INTEGER NOT NULL DEFAULT 4,
    keep_monthly INTEGER NOT NULL DEFAULT 6,
    enabled INTEGER NOT NULL DEFAULT 1,
    last_run_at INTEGER NOT NULL DEFAULT 0,
    last_ok_at INTEGER NOT NULL DEFAULT 0,
    stored_bytes INTEGER NOT NULL DEFAULT 0
) STRICT;

-- What has to be set up again after the panel came back from a backup on another server.
CREATE TABLE rebuild_items (
    id INTEGER PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('component', 'site', 'stack')),
    name TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'running', 'done', 'failed', 'skipped')),
    error TEXT NOT NULL DEFAULT '',
    UNIQUE (kind, name)
) STRICT;

-- Settings before and after a change, without secrets. Empty: it did not exist.
CREATE TABLE revisions (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    actor TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('site', 'cron', 'firewall', 'stack', 'settings')),
    object_id INTEGER NOT NULL DEFAULT 0,
    name TEXT NOT NULL,
    site_id INTEGER REFERENCES sites (id) ON DELETE CASCADE,
    before TEXT NOT NULL DEFAULT '',
    after TEXT NOT NULL DEFAULT '',
    undone_by INTEGER NOT NULL DEFAULT 0 -- the revision that went back
) STRICT;
CREATE INDEX revisions_object ON revisions (kind, object_id, id);
CREATE INDEX revisions_site ON revisions (site_id, id);

CREATE TABLE disk_health (
    name TEXT PRIMARY KEY, -- such as nvme0n1
    report TEXT NOT NULL,  -- JSON
    checked_at INTEGER NOT NULL
) STRICT;

-- One row at most.
CREATE TABLE mail_relay (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    host TEXT NOT NULL,
    port INTEGER NOT NULL,
    security TEXT NOT NULL CHECK (security IN ('starttls', 'tls')),
    username TEXT NOT NULL DEFAULT '',
    password_enc BLOB,
    sender TEXT NOT NULL,
    hourly_limit INTEGER NOT NULL DEFAULT 100
) STRICT;

ALTER TABLE cron_jobs ADD COLUMN catch_up INTEGER NOT NULL DEFAULT 0; -- a run missed while the server was off is made up
ALTER TABLE cron_jobs ADD COLUMN once_at INTEGER NOT NULL DEFAULT 0; -- runs only then; schedule is empty
ALTER TABLE uptime_checks ADD COLUMN kind TEXT NOT NULL DEFAULT 'http' CHECK (kind IN ('http', 'tcp', 'certificate', 'file'));
ALTER TABLE uptime_checks ADD COLUMN alert_after INTEGER NOT NULL DEFAULT 3; -- failures in a row
ALTER TABLE uptime_checks ADD COLUMN options TEXT NOT NULL DEFAULT '{}';
ALTER TABLE stacks ADD COLUMN background INTEGER NOT NULL DEFAULT 0; -- a module wants to be asked once a minute

-- +goose Down
ALTER TABLE stacks DROP COLUMN background;
ALTER TABLE uptime_checks DROP COLUMN options;
ALTER TABLE uptime_checks DROP COLUMN alert_after;
ALTER TABLE uptime_checks DROP COLUMN kind;
ALTER TABLE cron_jobs DROP COLUMN once_at;
ALTER TABLE cron_jobs DROP COLUMN catch_up;
DROP TABLE mail_relay;
DROP TABLE disk_health;
DROP TABLE revisions;
DROP TABLE rebuild_items;
DROP TABLE panel_backup_plan;
