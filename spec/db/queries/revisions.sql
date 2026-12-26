-- Settings before and after a change. Only internal/history writes and reads "before" and "after".
-- name: AddRevision :one
INSERT INTO revisions (at, actor, kind, object_id, name, site_id, before, after) VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: LastRevision :one
SELECT * FROM revisions WHERE kind = ? AND object_id = ? ORDER BY id DESC LIMIT 1;
-- name: ReviveRevisions :exec
-- What a revision took back counts again once that revision is undone itself.
UPDATE revisions SET undone_by = 0 WHERE undone_by = sqlc.arg(undone);
-- name: SetRevisionUndone :execrows
UPDATE revisions SET undone_by = ? WHERE id = ? AND undone_by = 0;
-- name: ListRevisions :many
-- Without the settings themselves, which can be large. Numbers of stacks and commands can come back after a deletion, so the age decides
-- whether the object is still the same one.
SELECT r.id, r.at, r.actor, r.kind, r.object_id, r.name, r.site_id, r.undone_by, r.before = '' AS created, r.after = '' AS deleted,
    CAST(CASE WHEN r.before = '' THEN '' ELSE json_extract(r.before, '$.head') END AS TEXT) AS head,
    CAST(CASE r.kind WHEN 'stack' THEN EXISTS (SELECT 1 FROM stacks WHERE stacks.id = r.object_id AND stacks.created_at <= r.at)
        WHEN 'cron' THEN EXISTS (SELECT 1 FROM cron_jobs WHERE cron_jobs.id = r.object_id AND cron_jobs.site_id = r.site_id AND cron_jobs.created_at <= r.at)
        ELSE 1 END AS INTEGER) AS same_object,
    CAST(NOT EXISTS (SELECT 1 FROM sites WHERE sites.id = r.site_id AND sites.state = 'trashed') AS INTEGER) AS site_live
FROM revisions r
WHERE (sqlc.narg(id) IS NULL OR r.id = sqlc.narg(id)) AND (sqlc.narg(before) IS NULL OR r.id < sqlc.narg(before))
  AND (sqlc.narg(kind) IS NULL OR r.kind = sqlc.narg(kind)) AND (sqlc.narg(object_id) IS NULL OR r.object_id = sqlc.narg(object_id))
  AND (sqlc.narg(site_id) IS NULL OR r.site_id = sqlc.narg(site_id))
  AND r.kind IN (SELECT value FROM json_each(sqlc.arg(kinds)))
  AND (CAST(sqlc.arg(rules_only) AS INTEGER) = 0 OR CASE r.kind WHEN 'firewall' THEN json_extract(r.before, '$.head.fields') LIKE '%"rules"%' ELSE 1 END)
  AND (CAST(sqlc.arg(all_sites) AS INTEGER) = 1 OR r.site_id IN (SELECT value FROM json_each(sqlc.arg(site_ids))))
ORDER BY r.id DESC LIMIT 50;
-- name: GetRevision :one
SELECT * FROM revisions WHERE id = ?;
-- name: TrimRevisions :exec
-- Runs with every new revision, so that nobody can fill the disk. Counts what a site has of one kind, or the server without a site, also
-- for objects that are gone. octet_length doesn't read the settings.
DELETE FROM revisions WHERE revisions.id IN (
    SELECT n.id FROM (
        SELECT r.id, row_number() OVER (PARTITION BY r.object_id ORDER BY r.id DESC) AS of_object, row_number() OVER (ORDER BY r.id DESC) AS of_all,
            sum(octet_length(r.before) + octet_length(r.after)) OVER (ORDER BY r.id DESC) AS bytes
        FROM revisions r WHERE r.kind = sqlc.arg(kind) AND r.site_id IS sqlc.narg(site_id)
    ) n WHERE n.of_object > 200 OR n.of_all > 1000 OR n.bytes > 8388608);
-- name: DeleteOldRevisions :exec
DELETE FROM revisions WHERE at < ?;
