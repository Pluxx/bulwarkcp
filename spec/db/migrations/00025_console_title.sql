-- +goose Up
ALTER TABLE coding_consoles ADD COLUMN title TEXT NOT NULL DEFAULT ''; -- empty: tool and folder name it

-- +goose Down
ALTER TABLE coding_consoles DROP COLUMN title;
