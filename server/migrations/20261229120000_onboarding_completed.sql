-- +goose Up
ALTER TABLE instance_state ADD COLUMN onboarding_completed BOOLEAN NOT NULL DEFAULT FALSE CHECK (onboarding_completed IN (0, 1));

-- Installations that already have an account finished the earlier onboarding.
UPDATE instance_state SET onboarding_completed = initialized;

-- +goose Down
ALTER TABLE instance_state DROP COLUMN onboarding_completed;
