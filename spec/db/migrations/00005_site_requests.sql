-- +goose Up
-- Requests by domain, counted from the access log: steps of 5 minutes for two days, of an hour for 90. No addresses are stored.
CREATE TABLE site_requests (
    site_id INTEGER NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    step INTEGER NOT NULL, -- seconds
    at INTEGER NOT NULL,
    domain TEXT NOT NULL, -- '' for names the site doesn't list
    requests INTEGER NOT NULL, bytes INTEGER NOT NULL, ms_total INTEGER NOT NULL,
    s2xx INTEGER NOT NULL, s3xx INTEGER NOT NULL, s4xx INTEGER NOT NULL, s5xx INTEGER NOT NULL,
    PRIMARY KEY (site_id, step, at, domain)
) STRICT, WITHOUT ROWID;

-- +goose Down
DROP TABLE site_requests;
