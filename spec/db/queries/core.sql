-- name: GetSetting :one
SELECT value FROM settings WHERE key = ?;
-- name: SetSetting :exec
INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value;

-- name: AddAudit :exec
INSERT INTO audit (at, actor_type, actor, user_id, action, target, site_id, detail, ip, ok) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: AddEvent :exec
INSERT INTO events (type, site_id, admin_only, data, at) VALUES (?, ?, ?, ?, ?);
-- name: EventsAfter :many
SELECT * FROM events WHERE id > ? ORDER BY id LIMIT 500;
-- name: LastEventID :one
SELECT CAST(coalesce(max(id), 0) AS INTEGER) FROM events;
-- name: FirstEventID :one
SELECT CAST(coalesce(min(id), 0) AS INTEGER) FROM events;
-- name: DeleteOldEvents :exec
DELETE FROM events WHERE at < ?;

-- name: CreateJob :one
INSERT INTO jobs (kind, title, args_enc, lock_key, site_id, stack_id, user_id, actor, run_after, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- One backup at a time: a night full of them must not keep people's jobs waiting.
-- Switching a feature and work on stacks wait for each other in order, so that no stack starts while Docker is switched off.
-- Of each customer one job runs at a time, and of all together two, so that nobody else has to wait for them.
-- name: ClaimJob :one
UPDATE jobs SET state = 'running', started_at = sqlc.arg(now) WHERE id = (
    SELECT j.id FROM jobs j WHERE j.state = 'queued' AND j.run_after <= sqlc.arg(now)
      AND (j.lock_key = '' OR NOT EXISTS (
        SELECT 1 FROM jobs o WHERE o.lock_key = j.lock_key AND (o.state = 'running' OR (o.state = 'queued' AND o.id < j.id))))
      AND (j.kind <> 'backup.run' OR NOT EXISTS (SELECT 1 FROM jobs b WHERE b.kind = 'backup.run' AND b.state = 'running'))
      AND (j.kind <> 'feature.set' OR NOT EXISTS (
        SELECT 1 FROM jobs s WHERE s.stack_id IS NOT NULL AND (s.state = 'running' OR (s.state = 'queued' AND s.id < j.id))))
      AND (j.stack_id IS NULL OR NOT EXISTS (
        SELECT 1 FROM jobs f WHERE f.kind = 'feature.set' AND (f.state = 'running' OR (f.state = 'queued' AND f.id < j.id))))
      AND (j.kind = 'site.suspend' OR NOT EXISTS (SELECT 1 FROM customer_sites c WHERE c.site_id = j.site_id) OR (
        (j.kind = 'backup.run' OR NOT EXISTS (
          SELECT 1 FROM jobs r JOIN customer_sites a ON a.site_id = r.site_id JOIN customer_sites b ON b.user_id = a.user_id
          WHERE r.state = 'running' AND r.kind <> 'backup.run' AND b.site_id = j.site_id))
        AND (SELECT count(DISTINCT r.id) FROM jobs r JOIN customer_sites a ON a.site_id = r.site_id WHERE r.state = 'running') < 2))
    ORDER BY j.id LIMIT 1) RETURNING *;
-- name: CountFeatureJobs :one
SELECT count(*) FROM jobs WHERE kind = 'feature.set' AND state IN ('queued', 'running');
-- name: FinishJob :exec
-- The arguments may hold a password, and nothing needs them again.
UPDATE jobs SET state = ?, error = ?, result = ?, finished_at = ?, args_enc = x'' WHERE id = ?;
-- name: CancelQueuedJob :execrows
UPDATE jobs SET state = 'canceled', finished_at = ? WHERE id = ? AND state = 'queued';
-- name: RequestJobCancel :exec
UPDATE jobs SET cancel = 1 WHERE id = ? AND state = 'running';
-- Work that would leave a site half made or half deleted goes on.
-- name: CancelJobsOfSite :exec
UPDATE jobs SET state = CASE state WHEN 'queued' THEN 'canceled' ELSE state END, cancel = CASE state WHEN 'running' THEN 1 ELSE cancel END,
    finished_at = CASE state WHEN 'queued' THEN sqlc.arg(now) ELSE finished_at END
WHERE site_id = sqlc.arg(site_id) AND state IN ('queued', 'running') AND kind NOT IN ('site.create', 'site.apply', 'site.trash', 'site.restore', 'site.purge', 'site.suspend', 'site.resume');
-- name: CountQueuedJobsOfUser :one
SELECT count(*) FROM jobs WHERE user_id = ? AND state = 'queued';
-- name: CountJobsOfUserSince :one
SELECT count(*) FROM jobs WHERE user_id = ? AND kind = ? AND created_at > ?;
-- name: CanceledRunningJobs :many
SELECT id FROM jobs WHERE state = 'running' AND cancel = 1;
-- name: FailInterruptedJobs :execrows
UPDATE jobs SET state = 'failed', error = 'The panel restarted while this job was running. Start it again.', finished_at = ? WHERE state = 'running';
-- name: GetJob :one
SELECT * FROM jobs WHERE id = ?;
-- name: ListJobs :many
SELECT * FROM jobs WHERE (sqlc.narg(before) IS NULL OR id < sqlc.narg(before))
  AND (sqlc.narg(site_id) IS NULL OR site_id = sqlc.narg(site_id))
  AND (sqlc.narg(stack_id) IS NULL OR stack_id = sqlc.narg(stack_id))
  AND (sqlc.narg(state) IS NULL OR state = sqlc.narg(state))
ORDER BY id DESC LIMIT 100;
-- name: AddJobLog :exec
INSERT INTO job_logs (job_id, line) VALUES (?, ?);
-- name: JobLog :many
SELECT line FROM (SELECT id, line FROM job_logs WHERE job_id = ? ORDER BY id DESC LIMIT 5000) ORDER BY id;
-- name: DeleteOldJobs :exec
DELETE FROM jobs WHERE finished_at > 0 AND finished_at < ?;

-- name: ListAudit :many
SELECT * FROM audit WHERE (sqlc.narg(before) IS NULL OR id < sqlc.narg(before))
  AND (sqlc.narg(site_id) IS NULL OR site_id = sqlc.narg(site_id))
  AND (CAST(sqlc.arg(q) AS TEXT) = '' OR instr(lower(actor || ' ' || action || ' ' || target || ' ' || ip), CAST(sqlc.arg(q) AS TEXT)) > 0)
ORDER BY id DESC LIMIT 100;

-- Search: the caller filters by access, so only site rows come without a limit.
-- name: SearchSites :many
SELECT s.id, s.name, s.state, CAST(coalesce(min(d.domain), '') AS TEXT) AS domain FROM sites s LEFT JOIN site_domains d ON d.site_id = s.id
WHERE instr(s.name, CAST(sqlc.arg(q) AS TEXT)) > 0 OR instr(d.domain, CAST(sqlc.arg(q) AS TEXT)) > 0 GROUP BY s.id ORDER BY s.name;
-- name: SearchDatabases :many
SELECT id, site_id, engine, name FROM databases WHERE instr(name, CAST(sqlc.arg(q) AS TEXT)) > 0 ORDER BY name;
-- name: SearchStacks :many
SELECT id, name, recipe FROM stacks WHERE instr(name, CAST(sqlc.arg(q) AS TEXT)) > 0 OR instr(lower(recipe), CAST(sqlc.arg(q) AS TEXT)) > 0 ORDER BY name LIMIT 20;
-- name: SearchUsers :many
SELECT id, email, name, role FROM users WHERE instr(lower(email || ' ' || name), CAST(sqlc.arg(q) AS TEXT)) > 0 ORDER BY email LIMIT 20;

-- name: CountUsersWithoutSecondFactor :one
SELECT count(*) FROM users u WHERE u.disabled = 0 AND u.totp_enabled = 0 AND NOT EXISTS (SELECT 1 FROM passkeys p WHERE p.user_id = u.id);
-- name: SitesWithoutBackup :many
SELECT id, name FROM sites s WHERE s.state <> 'trashed' AND NOT EXISTS (SELECT 1 FROM backup_plans b WHERE b.site_id = s.id AND b.enabled = 1) ORDER BY name;
-- name: DeleteOldAudit :exec
DELETE FROM audit WHERE at < ?;
