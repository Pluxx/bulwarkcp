-- +goose Up
-- Who has read which alert. An alert that gets worse is new again.
CREATE TABLE alert_reads (
    alert_id INTEGER NOT NULL REFERENCES alerts (id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (alert_id, user_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX alert_reads_user ON alert_reads (user_id);

-- When an account last had the overview open, and when before that. A visit ends after an hour without it.
CREATE TABLE visits (
    user_id INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    seen_at INTEGER NOT NULL,
    before_at INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX audit_failed_sign_ins ON audit (at) WHERE ok = 0 AND action IN ('Login', 'LoginTotp', 'LoginRecovery', 'LoginPasskeyFinish');

-- +goose Down
DROP INDEX audit_failed_sign_ins;
DROP TABLE visits;
DROP TABLE alert_reads;
