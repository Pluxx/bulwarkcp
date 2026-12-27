-- +goose Up
ALTER TABLE users ADD COLUMN email_minutes INTEGER NOT NULL DEFAULT 5 CHECK (email_minutes BETWEEN 1 AND 10); -- how long whole email addresses stay on screen

-- +goose Down
ALTER TABLE users DROP COLUMN email_minutes;
