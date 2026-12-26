-- +goose Up
-- SQLite gives the number of the last deleted row to the next one. A job, a link or an alert that still names the old row would then mean
-- somebody else's. The queries that add rows to these tables take their number from here.
CREATE TABLE used_ids (
    name TEXT PRIMARY KEY,
    id INTEGER NOT NULL -- the highest one ever
) STRICT;
INSERT INTO used_ids (name, id) SELECT 'databases', coalesce(max(id), 0) FROM databases;
INSERT INTO used_ids (name, id) SELECT 'stacks', coalesce(max(id), 0) FROM stacks;
INSERT INTO used_ids (name, id) SELECT 'certificates', coalesce(max(id), 0) FROM certificates;
INSERT INTO used_ids (name, id) SELECT 'dns_accounts', coalesce(max(id), 0) FROM dns_accounts;
INSERT INTO used_ids (name, id) SELECT 'backup_targets', coalesce(max(id), 0) FROM backup_targets;
INSERT INTO used_ids (name, id) SELECT 'cron_jobs', coalesce(max(id), 0) FROM cron_jobs;
INSERT INTO used_ids (name, id) SELECT 'uptime_checks', coalesce(max(id), 0) FROM uptime_checks;
INSERT INTO used_ids (name, id) SELECT 'channels', coalesce(max(id), 0) FROM channels;
INSERT INTO used_ids (name, id) SELECT 'firewall_rules', coalesce(max(id), 0) FROM firewall_rules;

-- +goose StatementBegin
CREATE TRIGGER databases_used_id AFTER INSERT ON databases BEGIN
    UPDATE used_ids SET id = max(id, NEW.id) WHERE name = 'databases';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER stacks_used_id AFTER INSERT ON stacks BEGIN
    UPDATE used_ids SET id = max(id, NEW.id) WHERE name = 'stacks';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER certificates_used_id AFTER INSERT ON certificates BEGIN
    UPDATE used_ids SET id = max(id, NEW.id) WHERE name = 'certificates';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER dns_accounts_used_id AFTER INSERT ON dns_accounts BEGIN
    UPDATE used_ids SET id = max(id, NEW.id) WHERE name = 'dns_accounts';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER backup_targets_used_id AFTER INSERT ON backup_targets BEGIN
    UPDATE used_ids SET id = max(id, NEW.id) WHERE name = 'backup_targets';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER cron_jobs_used_id AFTER INSERT ON cron_jobs BEGIN
    UPDATE used_ids SET id = max(id, NEW.id) WHERE name = 'cron_jobs';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER uptime_checks_used_id AFTER INSERT ON uptime_checks BEGIN
    UPDATE used_ids SET id = max(id, NEW.id) WHERE name = 'uptime_checks';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER channels_used_id AFTER INSERT ON channels BEGIN
    UPDATE used_ids SET id = max(id, NEW.id) WHERE name = 'channels';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER firewall_rules_used_id AFTER INSERT ON firewall_rules BEGIN
    UPDATE used_ids SET id = max(id, NEW.id) WHERE name = 'firewall_rules';
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER databases_used_id;
DROP TRIGGER stacks_used_id;
DROP TRIGGER certificates_used_id;
DROP TRIGGER dns_accounts_used_id;
DROP TRIGGER backup_targets_used_id;
DROP TRIGGER cron_jobs_used_id;
DROP TRIGGER uptime_checks_used_id;
DROP TRIGGER channels_used_id;
DROP TRIGGER firewall_rules_used_id;
DROP TABLE used_ids;
