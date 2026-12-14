-- +goose Up
ALTER TABLE users ADD COLUMN git_author_name TEXT NOT NULL DEFAULT '' CHECK (length(git_author_name) <= 100);
ALTER TABLE users ADD COLUMN git_author_email TEXT NOT NULL DEFAULT '' CHECK (length(git_author_email) <= 254);

-- +goose Down
ALTER TABLE users DROP COLUMN git_author_email;
ALTER TABLE users DROP COLUMN git_author_name;
