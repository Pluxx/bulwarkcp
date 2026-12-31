-- name: ListVpnDevices :many
SELECT sqlc.embed(vpn_devices), users.name AS owner FROM vpn_devices JOIN users ON users.id = vpn_devices.user_id ORDER BY vpn_devices.name, vpn_devices.id;
-- name: GetVpnDevice :one
SELECT * FROM vpn_devices WHERE id = ?;
-- name: AddVpnDevice :one
INSERT INTO vpn_devices (user_id, name, public_key, preshared_enc, host, everything, created_at) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id;
-- name: DeleteVpnDevice :exec
DELETE FROM vpn_devices WHERE id = ?;
