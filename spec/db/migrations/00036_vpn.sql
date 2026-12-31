-- +goose Up
-- Devices of the VPN, see ADR 052. Their private keys are never stored.
CREATE TABLE vpn_devices (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    public_key TEXT NOT NULL UNIQUE,
    preshared_enc BLOB NOT NULL,
    host INTEGER NOT NULL UNIQUE, -- last part of its address
    everything INTEGER NOT NULL, -- 1: all traffic, 0: only this server
    created_at INTEGER NOT NULL
);
-- Agents that the agents of a workspace may ask, see ADR 053. JSON; empty: off.
ALTER TABLE coding_workspaces ADD COLUMN helpers TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE coding_workspaces DROP COLUMN helpers;
DROP TABLE vpn_devices;
