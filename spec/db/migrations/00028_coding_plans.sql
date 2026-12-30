-- +goose Up
-- Tasks that an agent begins with by itself at a planned time.
CREATE TABLE coding_plans (
    console_id INTEGER PRIMARY KEY REFERENCES coding_consoles (id) ON DELETE CASCADE,
    enabled INTEGER NOT NULL DEFAULT 0,
    days INTEGER NOT NULL DEFAULT 127, -- a bit for each weekday, Sunday is the lowest
    minute INTEGER NOT NULL DEFAULT 300, -- of the day, in the server's time zone
    task TEXT NOT NULL,
    limit_minutes INTEGER NOT NULL, -- after that the console goes to sleep, unless a person has opened it
    done_at INTEGER NOT NULL DEFAULT 0, -- the planned time that is dealt with, or when the plan was saved
    stop_at INTEGER NOT NULL DEFAULT 0 -- when the run that goes on has to end
);

-- +goose Down
DROP TABLE coding_plans;
