-- +goose Up
-- One row for each provider of language models that an owner entered something for. The IDs come from the LLM Module (ADR 029).
CREATE TABLE ai_providers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL DEFAULT '', -- to show it while the module is away
    key_enc BLOB NOT NULL DEFAULT x'',
    region TEXT NOT NULL DEFAULT '' -- one of the provider's addresses, empty for the usual one
) STRICT, WITHOUT ROWID;

-- Consent is given for one provider and one purpose: the assistant sends far more than the log check.
CREATE TABLE ai_consents (
    provider TEXT NOT NULL,
    purpose TEXT NOT NULL CHECK (purpose IN ('assistant', 'logcheck')),
    place TEXT NOT NULL, -- the region, or the address of an own server: another one needs a new consent
    at INTEGER NOT NULL,
    PRIMARY KEY (provider, purpose)
) STRICT, WITHOUT ROWID;

-- The history of a conversation belongs to one provider. Those without one, from the previous version on this schema, can only be read.
ALTER TABLE ai_conversations ADD COLUMN provider TEXT NOT NULL DEFAULT '';
UPDATE ai_conversations SET provider = CASE (SELECT value FROM settings WHERE key = 'ai.provider') WHEN 'own' THEN 'own' ELSE 'anthropic' END;

-- The log check (ADR 028) keeps numbers and fixed words only.
CREATE TABLE log_checks (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    planned INTEGER NOT NULL,         -- 0: started by a person, so it neither asks the AI nor closes an alert
    hours INTEGER NOT NULL,           -- that it covers
    days INTEGER NOT NULL,            -- it was compared with
    truncated INTEGER NOT NULL,
    verdict TEXT NOT NULL,            -- the higher one of rules and AI
    rules TEXT NOT NULL,              -- verdict of the fixed rules
    counts TEXT NOT NULL,             -- jobs.LogRow as JSON
    ai_state TEXT NOT NULL DEFAULT '' CHECK (ai_state IN ('', 'waiting', 'done', 'failed')),
    ai TEXT NOT NULL DEFAULT '{}'     -- jobs.LogAI as JSON
) STRICT;
CREATE INDEX log_checks_at ON log_checks (at);
CREATE TABLE log_days (
    day TEXT NOT NULL,
    site_id INTEGER NOT NULL,         -- 0: the whole server
    what TEXT NOT NULL,
    value INTEGER NOT NULL,
    hours INTEGER NOT NULL,           -- that the value covers
    PRIMARY KEY (site_id, day, what)
) STRICT, WITHOUT ROWID;

-- What exactly is wrong. An open alert is sent again when it changes.
ALTER TABLE alerts ADD COLUMN cause TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE alerts DROP COLUMN cause;
DROP TABLE log_days;
DROP TABLE log_checks;
ALTER TABLE ai_conversations DROP COLUMN provider;
DROP TABLE ai_consents;
DROP TABLE ai_providers;
