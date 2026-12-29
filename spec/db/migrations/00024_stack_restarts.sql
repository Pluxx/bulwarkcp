-- +goose Up
-- Planned restarts of stacks, and what each stack takes of the disk.
CREATE TABLE stack_restarts (
    stack_id INTEGER PRIMARY KEY REFERENCES stacks (id) ON DELETE CASCADE,
    enabled INTEGER NOT NULL DEFAULT 0,
    days INTEGER NOT NULL DEFAULT 127, -- a bit for each weekday, Sunday is the lowest
    minute INTEGER NOT NULL DEFAULT 300, -- of the day, in the server's time zone
    warn INTEGER NOT NULL DEFAULT 0, -- tell the players before
    message TEXT NOT NULL DEFAULT '',
    done_at INTEGER NOT NULL DEFAULT 0, -- the planned time that is dealt with, or when the plan was saved
    warned_for INTEGER NOT NULL DEFAULT 0, -- the planned time of the last warning
    warned_min INTEGER NOT NULL DEFAULT 0 -- and how many minutes before it that was
);
CREATE TABLE stack_disk (
    stack_id INTEGER PRIMARY KEY REFERENCES stacks (id) ON DELETE CASCADE,
    volumes INTEGER NOT NULL,
    images INTEGER NOT NULL,
    project INTEGER NOT NULL,
    measured_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE stack_disk;
DROP TABLE stack_restarts;
