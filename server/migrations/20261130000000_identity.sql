-- +goose Up
CREATE TABLE instance_state (
 id smallint PRIMARY KEY CHECK (id=1), initialized boolean NOT NULL DEFAULT false,
 initialized_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK (initialized = (initialized_at IS NOT NULL))
);
INSERT INTO instance_state(id) VALUES(1);
CREATE TABLE users (
 id uuid PRIMARY KEY, name varchar(100) NOT NULL, email varchar(254) NOT NULL,
 password_hash text NOT NULL, role varchar(20) NOT NULL DEFAULT 'user' CHECK(role IN ('admin','user')),
 is_active boolean NOT NULL DEFAULT true, last_login_at timestamptz, password_changed_at timestamptz NOT NULL DEFAULT now(),
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), deleted_at timestamptz
);
CREATE UNIQUE INDEX users_email ON users(lower(email));
CREATE TABLE sessions (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users, token_family_id uuid NOT NULL UNIQUE,
 refresh_token_hash text NOT NULL UNIQUE, user_agent text NOT NULL, ip_address inet,
 expires_at timestamptz NOT NULL, last_used_at timestamptz NOT NULL DEFAULT now(), revoked_at timestamptz, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user ON sessions(user_id);
CREATE INDEX sessions_expiry ON sessions(expires_at);
CREATE TABLE refresh_history (hash text PRIMARY KEY, session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE);
-- +goose Down
DROP TABLE refresh_history, sessions, users, instance_state;
