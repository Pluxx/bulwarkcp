-- +goose Up
-- What an owner gives a customer. Such a user is stored as a viewer, so that an older version of the panel lets them change nothing.
CREATE TABLE customers (
    user_id INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    max_sites INTEGER NOT NULL,
    max_databases INTEGER NOT NULL,
    disk_mb INTEGER NOT NULL,        -- 0: no limit
    memory_mb INTEGER NOT NULL,      -- of each site
    cpu_percent INTEGER NOT NULL,    -- of each site
    shell INTEGER NOT NULL,          -- may use SSH
    paused_sites TEXT NOT NULL DEFAULT '[]' -- IDs of the sites that went offline with the account
) STRICT;
CREATE VIEW customer_sites AS SELECT g.site_id, g.user_id FROM site_grants g JOIN customers c ON c.user_id = g.user_id;
-- Logs and backups are kept by the name of the site. A customer must not get those of a deleted site by taking its name.
CREATE TABLE retired_names (name TEXT PRIMARY KEY) STRICT;
ALTER TABLE invites ADD COLUMN customer TEXT NOT NULL DEFAULT ''; -- the limits as JSON

ALTER TABLE ssh_keys ADD COLUMN shell INTEGER NOT NULL DEFAULT 0; -- also for a shell, not only for SFTP
ALTER TABLE backup_plans ADD COLUMN stored_bytes INTEGER NOT NULL DEFAULT 0; -- what the snapshots take in the repository

-- +goose Down
ALTER TABLE ssh_keys DROP COLUMN shell;
ALTER TABLE backup_plans DROP COLUMN stored_bytes;
ALTER TABLE invites DROP COLUMN customer;
DROP TABLE retired_names;
DROP VIEW customer_sites;
DROP TABLE customers;
