-- +goose Up
-- Domains whose address records the panel keeps at a DNS provider, see ADR 045.
CREATE TABLE dns_records (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    domain TEXT NOT NULL UNIQUE,
    dns_account_id INTEGER NOT NULL REFERENCES dns_accounts (id),
    state TEXT NOT NULL DEFAULT 'pending', -- pending, ok, failed
    ipv4 TEXT NOT NULL DEFAULT '', -- what the panel wrote or found there; only that may be replaced
    ipv6 TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    changed_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE dns_records;
