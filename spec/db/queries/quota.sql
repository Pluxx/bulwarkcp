-- What the kernel charged a site when it was measured, and the limit that followed from it, under quota-used:<site>.
-- name: DeleteQuotaUse :exec
DELETE FROM settings WHERE key = ?;
-- name: DeleteQuotaUses :exec
DELETE FROM settings WHERE key GLOB 'quota-used:*';
