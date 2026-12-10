-- +goose Up
-- Sessions run on the shared base image, so projects no longer keep a built
-- image or its build records.
DROP TABLE sandboxes;

-- +goose Down
-- The dropped build records cannot be restored. Deliberately fail and keep
-- the version applied.
SELECT mobius_sandboxes_cannot_be_restored();
