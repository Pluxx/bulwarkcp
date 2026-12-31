-- name: ListVpnDevices :many
SELECT * FROM vpn_devices ORDER BY name, id;
-- name: GetVpnDevice :one
SELECT * FROM vpn_devices WHERE id = ?;
-- name: AddVpnDevice :one
INSERT INTO vpn_devices (name, public_key, preshared_enc, host, everything, created_at) VALUES (?, ?, ?, ?, ?, ?) RETURNING id;
-- name: DeleteVpnDevice :exec
DELETE FROM vpn_devices WHERE id = ?;
-- name: DeleteAllVpnDevices :exec
DELETE FROM vpn_devices;
