-- Queries of files from a URL.
-- name: SetRunningJobArgs :exec
UPDATE jobs SET args_enc = ? WHERE id = ? AND state = 'running';
