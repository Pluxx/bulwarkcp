-- +goose Up
-- Alerts about scheduled commands, muted messages, the history of outages and the end of domain registrations.
ALTER TABLE cron_jobs ADD COLUMN alert INTEGER NOT NULL DEFAULT 1; -- raise an alert when the command fails
ALTER TABLE alerts ADD COLUMN held INTEGER NOT NULL DEFAULT 0; -- the message waits for the end of a mute

CREATE TABLE alert_mutes (
    site_id INTEGER REFERENCES sites (id) ON DELETE CASCADE, -- NULL: all alerts
    until INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX alert_mutes_site ON alert_mutes (coalesce(site_id, 0));

CREATE TABLE uptime_outages (
    id INTEGER PRIMARY KEY,
    check_id INTEGER NOT NULL REFERENCES uptime_checks (id) ON DELETE CASCADE,
    started_at INTEGER NOT NULL,
    ended_at INTEGER NOT NULL DEFAULT 0, -- 0: still down
    confirmed INTEGER NOT NULL DEFAULT 0, -- failed often enough to count
    reason TEXT NOT NULL
) STRICT;
CREATE INDEX uptime_outages_check ON uptime_outages (check_id, started_at);

-- The times in which a check was really watched: neither paused time nor time without the panel counts.
CREATE TABLE uptime_periods (
    id INTEGER PRIMARY KEY,
    check_id INTEGER NOT NULL REFERENCES uptime_checks (id) ON DELETE CASCADE,
    started_at INTEGER NOT NULL,
    ended_at INTEGER NOT NULL,
    closed INTEGER NOT NULL DEFAULT 0 -- the next look starts a new one
) STRICT;
CREATE INDEX uptime_periods_check ON uptime_periods (check_id, ended_at);

CREATE TABLE domain_expiry (
    domain TEXT PRIMARY KEY, -- as registered, such as example.com
    expires_at INTEGER NOT NULL DEFAULT 0, -- 0: unknown
    checked_at INTEGER NOT NULL DEFAULT 0
) STRICT;

-- +goose Down
DROP TABLE domain_expiry;
DROP TABLE uptime_periods;
DROP TABLE uptime_outages;
DROP TABLE alert_mutes;
ALTER TABLE alerts DROP COLUMN held;
ALTER TABLE cron_jobs DROP COLUMN alert;
