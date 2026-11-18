-- +goose Up
-- What people see for a product and its kinds. NULL shows the name as it
-- is, and a NULL logo shows none. The checks mirror the write path's, so a direct write cannot store
-- what a push would refuse.
ALTER TABLE domains ADD COLUMN display_name TEXT CHECK (length(display_name) BETWEEN 1 AND 64);
ALTER TABLE domains ADD COLUMN logo_url TEXT CHECK (length(logo_url) BETWEEN 1 AND 90000);
ALTER TABLE kinds ADD COLUMN display_name TEXT CHECK (length(display_name) BETWEEN 1 AND 64);

-- +goose Down
ALTER TABLE kinds DROP COLUMN display_name;
ALTER TABLE domains DROP COLUMN logo_url;
ALTER TABLE domains DROP COLUMN display_name;
