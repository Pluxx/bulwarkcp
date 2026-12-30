-- Queries of the monitoring area.
-- name: AddSample :exec
INSERT OR REPLACE INTO metrics (at, sample) VALUES (?, ?);
-- name: SamplesBetween :many
SELECT * FROM metrics WHERE at >= sqlc.arg(from) AND at < sqlc.arg(until) ORDER BY at LIMIT 500;
-- name: LatestSample :many
SELECT * FROM metrics WHERE at >= ? ORDER BY at DESC LIMIT 1;
-- name: FirstFineSample :many
SELECT at FROM metrics WHERE at < sqlc.arg(before) AND at % CAST(sqlc.arg(step) AS INTEGER) <> 0 ORDER BY at LIMIT 1;
-- name: DeleteSamples :exec
DELETE FROM metrics WHERE at >= sqlc.arg(from) AND at < sqlc.arg(until);
-- name: MetricSites :many
SELECT id, name FROM sites WHERE state <> 'trashed' ORDER BY name;
-- name: MetricStacks :many
SELECT name FROM stacks ORDER BY name;

-- name: TrafficSites :many
SELECT id, name, config FROM sites WHERE state IN ('active', 'suspended') ORDER BY id;
-- name: AddTraffic :exec
INSERT INTO site_traffic (site_id, hour, requests, visitors, bytes, s2xx, s3xx, s4xx, s5xx, ms_total) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (site_id, hour) DO UPDATE SET requests = requests + excluded.requests, visitors = max(visitors, excluded.visitors), bytes = bytes + excluded.bytes,
    s2xx = s2xx + excluded.s2xx, s3xx = s3xx + excluded.s3xx, s4xx = s4xx + excluded.s4xx, s5xx = s5xx + excluded.s5xx, ms_total = ms_total + excluded.ms_total;
-- name: AddRequests :exec
INSERT INTO site_requests (site_id, step, at, domain, requests, bytes, ms_total, s2xx, s3xx, s4xx, s5xx) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (site_id, step, at, domain) DO UPDATE SET requests = requests + excluded.requests, bytes = bytes + excluded.bytes, ms_total = ms_total + excluded.ms_total,
    s2xx = s2xx + excluded.s2xx, s3xx = s3xx + excluded.s3xx, s4xx = s4xx + excluded.s4xx, s5xx = s5xx + excluded.s5xx;
-- name: SiteRequests :many
SELECT CAST(at / sqlc.arg(width) * sqlc.arg(width) AS INTEGER) AS start, CAST(sum(requests) AS INTEGER) AS requests, CAST(sum(bytes) AS INTEGER) AS bytes,
    CAST(sum(ms_total) AS INTEGER) AS ms_total, CAST(sum(s2xx) AS INTEGER) AS s2xx, CAST(sum(s3xx) AS INTEGER) AS s3xx,
    CAST(sum(s4xx) AS INTEGER) AS s4xx, CAST(sum(s5xx) AS INTEGER) AS s5xx
FROM site_requests WHERE site_id = sqlc.arg(site_id) AND step = sqlc.arg(step) AND at >= sqlc.arg(since)
    AND (sqlc.narg(domain) IS NULL OR domain = sqlc.narg(domain))
GROUP BY start ORDER BY start;
-- name: RequestsByDomain :many
SELECT domain, CAST(sum(requests) AS INTEGER) AS requests, CAST(sum(bytes) AS INTEGER) AS bytes, CAST(sum(ms_total) AS INTEGER) AS ms_total,
    CAST(sum(s4xx) AS INTEGER) AS s4xx, CAST(sum(s5xx) AS INTEGER) AS s5xx
FROM site_requests WHERE site_id = ? AND step = ? AND at >= sqlc.arg(since) GROUP BY domain ORDER BY sum(requests) DESC, domain;
-- name: DeleteOldRequests :exec
DELETE FROM site_requests WHERE (step = 300 AND at < sqlc.arg(fine)) OR (step = 3600 AND at < sqlc.arg(coarse));
-- name: AddTopPath :exec
INSERT INTO site_top_paths (site_id, day, path, requests, errors) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (site_id, day, path) DO UPDATE SET requests = requests + excluded.requests, errors = errors + excluded.errors;
-- name: TrimTopPaths :exec
-- Only above a limit: cut after every batch, a path that becomes popular later in the day would never get in.
DELETE FROM site_top_paths WHERE site_top_paths.site_id = sqlc.arg(site_id) AND site_top_paths.day = sqlc.arg(day) AND site_top_paths.path NOT IN (
    SELECT t.path FROM site_top_paths t WHERE t.site_id = sqlc.arg(site_id) AND t.day = sqlc.arg(day) ORDER BY t.requests DESC, t.path LIMIT sqlc.arg(keep))
    AND (SELECT count(*) FROM site_top_paths c WHERE c.site_id = sqlc.arg(site_id) AND c.day = sqlc.arg(day)) > sqlc.arg(above);
-- name: SiteTraffic :many
SELECT * FROM site_traffic WHERE site_id = ? AND hour >= ? ORDER BY hour LIMIT 2200;
-- name: SiteTopPaths :many
SELECT path, CAST(sum(requests) AS INTEGER) AS requests, CAST(sum(errors) AS INTEGER) AS errors FROM site_top_paths
WHERE site_id = ? AND day >= ? GROUP BY path ORDER BY sum(requests) DESC, path LIMIT 50;
-- name: TrafficTotals :many
SELECT site_id, CAST(sum(requests) AS INTEGER) AS requests, CAST(sum(s5xx) AS INTEGER) AS errors FROM site_traffic WHERE hour >= ? GROUP BY site_id;
-- name: DeleteOldTraffic :exec
DELETE FROM site_traffic WHERE hour < ?;
-- name: DeleteOldTopPaths :exec
DELETE FROM site_top_paths WHERE day < ?;

-- name: DueUptimeChecks :many
SELECT c.* FROM uptime_checks c LEFT JOIN sites s ON s.id = c.site_id
WHERE c.enabled = 1 AND (c.site_id IS NULL OR s.state = 'active')
  AND c.checked_at + CASE WHEN c.failures > 0 AND c.failures < c.alert_after THEN 30 ELSE c.interval_s END <= CAST(sqlc.arg(now) AS INTEGER) ORDER BY c.checked_at LIMIT 200;
-- name: WatchedUptimeChecks :many
SELECT c.id FROM uptime_checks c LEFT JOIN sites s ON s.id = c.site_id WHERE c.enabled = 1 AND (c.site_id IS NULL OR s.state = 'active');
-- name: ListUptimeChecks :many
SELECT * FROM uptime_checks ORDER BY url, id;
-- name: GetUptimeCheck :one
SELECT * FROM uptime_checks WHERE id = ?;
-- name: CreateUptimeCheck :one
INSERT INTO uptime_checks (id, site_id, kind, url, keyword, options, alert_after, interval_s, enabled) VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'uptime_checks'), ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: UpdateUptimeCheck :exec
UPDATE uptime_checks SET site_id = ?, kind = ?, url = ?, keyword = ?, options = ?, alert_after = ?, interval_s = ?, enabled = ?, state = 'unknown', failures = 0, last_error = '', checked_at = 0 WHERE id = ?;
-- name: SetUptimeResult :execrows
UPDATE uptime_checks SET state = ?, failures = ?, last_ms = ?, last_error = ?, checked_at = ? WHERE id = ? AND kind = ? AND url = ? AND options = ?
  AND enabled = 1 AND keyword = ? AND alert_after = ? AND checked_at = CAST(sqlc.arg(was_checked_at) AS INTEGER);
-- name: DeleteUptimeCheck :exec
DELETE FROM uptime_checks WHERE id = ?;
-- name: DomainsOfSite :many
SELECT domain FROM site_domains WHERE site_id = ? ORDER BY domain;

-- name: OpenAlert :one
SELECT * FROM alerts WHERE key = ? AND resolved_at = 0;
-- name: GetAlert :one
SELECT * FROM alerts WHERE id = ?;
-- name: ListAlerts :many
SELECT * FROM alerts WHERE (CAST(sqlc.arg(only_open) AS INTEGER) = 0 OR resolved_at = 0) ORDER BY resolved_at = 0 DESC, id DESC LIMIT 200;
-- name: OpenAlertsBelow :many
SELECT * FROM alerts WHERE resolved_at = 0 AND substr(key, 1, length(CAST(sqlc.arg(prefix) AS TEXT))) = CAST(sqlc.arg(prefix) AS TEXT) ORDER BY id;
-- name: CreateAlert :one
INSERT INTO alerts (key, severity, title, detail, cause, site_id, opened_at, push_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: ChangeAlert :exec
UPDATE alerts SET severity = ?, title = ?, detail = ?, cause = ?, push_at = ? WHERE id = ?;
-- name: ResolveAlert :many
UPDATE alerts SET resolved_at = ? WHERE key = ? AND resolved_at = 0 RETURNING *;
-- name: SetAlertNotified :exec
UPDATE alerts SET notified = 1 WHERE id = ?;
-- name: GetVisit :one
SELECT * FROM visits WHERE user_id = ?;
-- name: SetVisit :exec
INSERT INTO visits (user_id, seen_at, before_at) VALUES (?, ?, ?) ON CONFLICT (user_id) DO UPDATE SET seen_at = excluded.seen_at, before_at = excluded.before_at;
-- name: ListAlertReads :many
SELECT alert_id FROM alert_reads WHERE user_id = ?;
-- name: ReadAlert :exec
INSERT INTO alert_reads (alert_id, user_id) VALUES (?, ?) ON CONFLICT DO NOTHING;
-- name: ForgetAlertReads :exec
DELETE FROM alert_reads WHERE alert_id = ?;
-- name: DeleteOldAlerts :exec
DELETE FROM alerts WHERE resolved_at > 0 AND resolved_at < ?;

-- name: ListChannels :many
SELECT * FROM channels ORDER BY name, id;
-- name: GetChannel :one
SELECT * FROM channels WHERE id = ?;
-- name: CreateChannel :one
INSERT INTO channels (id, name, kind, config_enc, min_severity, enabled) VALUES ((SELECT u.id + 1 FROM used_ids u WHERE u.name = 'channels'), ?, ?, ?, ?, ?) RETURNING id;
-- name: UpdateChannel :exec
UPDATE channels SET name = ?, kind = ?, config_enc = ?, min_severity = ?, enabled = ?, last_error = '' WHERE id = ?;
-- name: SetChannelError :exec
UPDATE channels SET last_error = ? WHERE id = ?;
-- name: DeleteChannel :execrows
DELETE FROM channels WHERE id = ?;
-- name: DeleteTrafficCursor :exec
DELETE FROM settings WHERE key = ?;

-- name: DashboardDatabases :many
SELECT site_id FROM databases;
-- name: DashboardStacks :one
SELECT count(*) FROM stacks;
-- By anybody.
-- name: AlertWasRead :one
SELECT EXISTS (SELECT 1 FROM alert_reads WHERE alert_id = ?);

-- name: HoldAlert :exec
UPDATE alerts SET held = 1 WHERE id = ? AND resolved_at = 0;
-- name: HeldAlerts :many
-- Only those whose mute is over, so that the ones still muted don't use up the limit.
SELECT * FROM alerts a WHERE a.held != 0 AND a.resolved_at = 0
  AND NOT EXISTS (SELECT 1 FROM alert_mutes m WHERE m.until > CAST(sqlc.arg(now) AS INTEGER) AND (m.site_id IS NULL OR m.site_id = a.site_id)) ORDER BY a.id LIMIT 100;
-- name: ReleaseAlert :exec
UPDATE alerts SET held = 0 WHERE id = ?;

-- name: ListMutes :many
SELECT * FROM alert_mutes WHERE until > sqlc.arg(now);
-- name: DeleteMute :exec
DELETE FROM alert_mutes WHERE coalesce(site_id, 0) = CAST(sqlc.arg(site) AS INTEGER);
-- name: AddMute :exec
INSERT INTO alert_mutes (site_id, until) VALUES (?, ?);
-- name: DeleteOldMutes :exec
DELETE FROM alert_mutes WHERE until <= sqlc.arg(now);

-- name: OpenOutage :one
SELECT * FROM uptime_outages WHERE check_id = ? AND ended_at = 0;
-- name: AddOutage :exec
INSERT INTO uptime_outages (check_id, started_at, confirmed, reason) VALUES (?, ?, ?, ?);
-- name: ConfirmOutage :exec
UPDATE uptime_outages SET confirmed = 1, reason = ? WHERE id = ?;
-- name: EndOutage :exec
UPDATE uptime_outages SET ended_at = ? WHERE id = ?;
-- name: DeleteOutage :exec
DELETE FROM uptime_outages WHERE id = ?;
-- name: OutagesSince :many
SELECT * FROM uptime_outages WHERE confirmed != 0 AND (ended_at = 0 OR ended_at > sqlc.arg(since)) ORDER BY started_at DESC LIMIT 10000;
-- name: CheckOutages :many
SELECT * FROM uptime_outages WHERE check_id = ? AND confirmed != 0 ORDER BY started_at DESC LIMIT 100;
-- name: LastPeriod :one
SELECT * FROM uptime_periods WHERE check_id = ? ORDER BY ended_at DESC, id DESC LIMIT 1;
-- name: AddPeriod :exec
INSERT INTO uptime_periods (check_id, started_at, ended_at) VALUES (?, ?, ?);
-- name: ExtendPeriod :exec
UPDATE uptime_periods SET ended_at = ? WHERE id = ?;
-- name: ClosePeriods :exec
UPDATE uptime_periods SET closed = 1 WHERE check_id = ?;
-- name: PeriodsSince :many
SELECT * FROM uptime_periods WHERE ended_at > sqlc.arg(since) ORDER BY check_id, started_at LIMIT 100000;
-- name: CheckPeriods :many
SELECT * FROM uptime_periods WHERE check_id = ? AND ended_at > sqlc.arg(since) ORDER BY started_at LIMIT 10000;
-- name: DeleteOldOutages :exec
DELETE FROM uptime_outages WHERE ended_at > 0 AND ended_at < ?;
-- name: DeleteOldPeriods :exec
DELETE FROM uptime_periods WHERE ended_at < ?;

-- name: ListDomainExpiry :many
SELECT * FROM domain_expiry ORDER BY domain;
-- name: AddDomainExpiry :exec
INSERT INTO domain_expiry (domain) VALUES (?) ON CONFLICT DO NOTHING;
-- name: SetDomainExpiry :exec
UPDATE domain_expiry SET expires_at = ?, checked_at = ? WHERE domain = ?;
-- name: DeleteDomainExpiry :exec
DELETE FROM domain_expiry WHERE domain = ?;
-- name: ClearDomainExpiry :exec
DELETE FROM domain_expiry;
-- name: AllDomains :many
SELECT domain FROM site_domains ORDER BY domain LIMIT 5000;
-- name: StackBusy :one
-- Whether something is being done with a stack or the site of its app right now.
SELECT count(*) FROM jobs WHERE (stack_id = sqlc.arg(stack) OR site_id = sqlc.arg(site))
    AND (state = 'running' OR state = 'queued' AND run_after <= CAST(sqlc.arg(now) AS INTEGER));
