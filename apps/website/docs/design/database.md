---
title: Database design guide
description: SQLite storage architecture, schema tables, constraints, indexes, encryption and retention rules for a Mobius server.
---

# Database design guide

A Mobius server stores operational state in a single embedded SQLite database under `MOBIUS_SERVER_DATA_DIR/db/mobius.db`. Embedded Goose migrations in `apps/server/migrations/` manage the schema before the server opens its HTTP listener.

## Entity-relationship diagram

![Mobius SQLite entity-relationship diagram](/img/database-er-diagram.jpg)

## Storage boundaries

Mobius separates durable data across four layers so high-churn files and secrets stay isolated from relational state.

| Layer | Location | Contents |
| --- | --- | --- |
| SQLite database | `db/mobius.db` | Account and auth sessions, preferences, Git connections, projects, coding sessions, conversation events, attachment metadata, push devices, encrypted secrets, harness versions, monitoring rollups and the agent task queue. |
| Encrypted credential file | `credentials/` | LLM provider connections and model profiles, stored in an AES-256-GCM authenticated file managed by `modules/llm/filestore`. |
| Host filesystem | `projects/`, `harnesses/`, CLI login directories | Cloned Git repositories, session state directories, uploaded image blobs, installed harness binaries and provider CLI sign-ins. |
| In-memory state | Server process | In-flight LLM OAuth/CLI sign-in sessions, device pairing codes and short-window metric ring buffers (`15m` and `1h`). |

The mobile app does not use a local SQLite database. It stores device preferences and slash-command usage in AsyncStorage and pairing tokens in `expo-secure-store`.

## SQLite engine settings

`database.OpenSQLite` in `apps/server/internal/platform/database/sqlite.go` verifies the SQLite runtime and locks connection settings on startup:

- **Minimum version**: SQLite `3.51.3` or later.
- **Directory and file permissions**: `0700` for the `db/` directory and `0600` for `mobius.db`.
- **Journal mode**: `WAL` (`_journal_mode=WAL`).
- **Foreign keys**: enforced on every connection (`_foreign_keys=on`).
- **Transactions**: immediate write locks (`_txlock=immediate`) with a `5000` ms busy timeout (`_busy_timeout=5000`).
- **Durability and temp storage**: `synchronous=FULL` (`2`) and `PRAGMA temp_store = MEMORY`.
- **Connection pool**: `MaxOpenConns(1)` and `MaxIdleConns(1)` to serialize SQLite writes without `SQLITE_BUSY` contention. Long-running Docker and network operations run outside SQLite transactions under per-session locks in `runtime/sandbox`.
- **Shutdown maintenance**: `SQLite.Close` runs `PRAGMA optimize` before closing the pool.

## Timestamp convention

All SQLite timestamp columns store fixed-width UTC RFC3339 strings with nanosecond precision (`2006-01-02T15:04:05.000000000Z`) produced by `database.FormatTimestamp` and SQLite defaults `(strftime('%Y-%m-%dT%H:%M:%f', 'now') || '000000Z')`. Fixed width guarantees that SQL `ORDER BY`, `MAX()`, `<` and `>` match chronological order without string normalization. `metric_rollups.bucket` stores Unix timestamps in milliseconds (`INTEGER`) for numeric range scans.

## Tables by domain

The baseline migration `apps/server/migrations/20261216000001_initial.sql` defines 17 tables, 22 explicit indexes, 1 trigger and 1 singleton row in `instance_state`.

### Identity and authentication

| Table | Primary key | Purpose and invariants |
| --- | --- | --- |
| `instance_state` | `id` (`CHECK (id = 1)`) | Singleton installation metadata: `initialized`, `initialized_at`, `onboarding_completed` and `owner_id` (`REFERENCES users(id)`). Enforces `initialized = (initialized_at IS NOT NULL)`. |
| `users` | `id` | Single active account per installation (`role IN ('admin', 'user')`, `email` unique case-insensitively). Partial unique index `users_single_account` (`WHERE deleted_at IS NULL`) enforces the single-account rule. |
| `sessions` | `id` | Sign-in sessions with unique `refresh_token_hash`, `user_id` (`REFERENCES users(id)`), client `kind` (`mobile`, `web`, `api`, `unknown`), `device_model`, `expires_at` and `revoked_at`. |
| `refresh_history` | `hash` | Previously rotated refresh token hashes (`session_id REFERENCES sessions(id) ON DELETE CASCADE`). Reusing a recorded hash revokes the owning session. |

### Account preferences, secrets and push devices

| Table | Primary key | Purpose and invariants |
| --- | --- | --- |
| `user_settings` | `owner_id` (`REFERENCES users(id) ON DELETE CASCADE`) | Account defaults owned by `modules/preferences`: `default_harness`, nullable `default_git_connection_id` (`REFERENCES git_connections(id) ON DELETE SET NULL`), `git_author_name` and `git_author_email`. |
| `secrets` | `(owner_id, scope, scope_id, name)` | Hierarchical encrypted secrets (`scope IN ('user', 'project', 'session')`, `owner_id REFERENCES users(id) ON DELETE CASCADE`). Enforces empty `scope_id` for `user` scope and non-empty `scope_id` for `project` and `session` scopes. Deleting a project or session removes its scoped rows in the same transaction. |
| `push_devices` | `token` | Expo push tokens (`owner_id REFERENCES users(id) ON DELETE CASCADE`, `platform IN ('ios', 'android')`), capped at 20 devices per account with oldest tokens evicted first. |

### Git providers and projects

| Table | Primary key | Purpose and invariants |
| --- | --- | --- |
| `git_connections` | `id` | Connected GitHub, GitLab and Gitea accounts (`owner_id REFERENCES users(id) ON DELETE CASCADE`), with `sealed_token`, `status` (`verified`, `unverified`, `invalid`) and `managed` flag for environment-synced tokens. Partial unique indexes prevent duplicate accounts per host or duplicate managed tokens per provider. |
| `projects` | `id` | Repositories and workspace configuration (`git_connection_id REFERENCES git_connections(id)`), `default_branch`, `setup_instructions`, `sandbox_image` (max 63 chars), `starred_at` and soft-delete `deleted_at`. |

### Sessions, transcripts and attachments

| Table | Primary key | Purpose and invariants |
| --- | --- | --- |
| `project_sessions` | `id` | Coding sessions referencing `projects(id)`, `users(id)` and nullable `git_connections(id)`. Tracks lifecycle `status` (`starting`, `ready`, `failed`), `approval` (`auto`, `ask`), `harness_kind`, `profile_id`, `container_id`, cached PR metadata (`pr_number >= 0`) and serialized slash commands and prompt capabilities. |
| `session_events` | `(session_id, seq)` (`WITHOUT ROWID`) | Append-only event-sourced conversation log (`session_id REFERENCES project_sessions(id) ON DELETE CASCADE`, `seq > 0`). Stores event payloads as JSON in `data`. |
| `session_attachments` | `id` | Uploaded image attachment metadata (`session_id REFERENCES project_sessions(id) ON DELETE CASCADE`, non-negative `size`, `width` and `height`). Image bytes live in the session state directory on disk. |

### Task queue

| Table | Primary key | Purpose and invariants |
| --- | --- | --- |
| `task_settings` | `owner_id` (`REFERENCES users(id) ON DELETE CASCADE`) | Queue concurrency mode (`paused`, `auto`, `one`, `two`, `four`). |
| `agent_tasks` | `position` (`AUTOINCREMENT`) | FIFO prompt queue with unique NanoID `id`, idempotency key `UNIQUE(owner_id, request_id)`, `owner_id` and `session_id` cascading FKs and `status` (`queued`, `running`, `cancelled`, `failed`, `done`). Partial unique index `one_running_task` enforces at most one running task per session. |

The `finish_agent_task` `AFTER INSERT` trigger on `session_events` fires on `turn_ended` events and transitions any `running` task for that session to `done`, `cancelled` or `failed`. On `error`, it extracts up to 500 characters from the latest `error` event recorded after that turn's `turn_started` event.

### Harnesses and monitoring

| Table | Primary key | Purpose and invariants |
| --- | --- | --- |
| `harness_versions` | `harness` | Installed, previous and latest stable versions per harness plus `auto_update` toggle and last check error. |
| `harness_rejected_versions` | `(harness, version)` | Versions skipped by auto-updates (`harness REFERENCES harness_versions(harness) ON DELETE CASCADE`). |
| `metric_rollups` | `(series, bucket)` (`WITHOUT ROWID`) | One-minute host and sandbox resource aggregates (`avg`, `max`, `samples > 0`) backing the `6h`, `24h` and `7d` monitoring ranges. |

## Indexes

Explicit secondary indexes support the server's read paths, cascade deletes and uniqueness invariants:

| Index | Table | Columns and predicate | Purpose |
| --- | --- | --- | --- |
| `users_email` (unique) | `users` | `(lower(email))` | Case-insensitive account lookup and uniqueness. |
| `users_single_account` (unique) | `users` | `((1)) WHERE deleted_at IS NULL` | Enforces one active account per installation. |
| `sessions_user` | `sessions` | `(user_id)` | Active device listing and password-change revocation. |
| `sessions_expiry` | `sessions` | `(expires_at)` | Periodic pruning of expired sessions. |
| `refresh_history_session` | `refresh_history` | `(session_id)` | Indexed cascade delete when pruning sessions. |
| `git_connections_owner` | `git_connections` | `(owner_id, provider, created_at, id)` | Ordered provider listing per account. |
| `git_account_id` (unique) | `git_connections` | `(owner_id, provider, host, account_id) WHERE account_id <> ''` | Prevents duplicate connections for the same provider account ID. |
| `git_login` (unique) | `git_connections` | `(owner_id, provider, host, account_login) WHERE account_login <> ''` | Prevents duplicate connections for the same login on a host. |
| `git_environment` (unique) | `git_connections` | `(owner_id, provider) WHERE managed = 1` | At most one environment-managed connection per provider. |
| `projects_git_connection` | `projects` | `(git_connection_id)` | Checks whether a Git connection is in use before disconnect. |
| `sessions_git_connection` | `project_sessions` | `(git_connection_id)` | Checks whether a Git connection is pinned by a session. |
| `project_sessions_by_project` | `project_sessions` | `(project_id, created_at)` | Session listing per project. |
| `project_sessions_owner` | `project_sessions` | `(owner_id, project_id)` | Owner-scoped session index and project activity aggregates. |
| `session_events_turns` | `session_events` | `(session_id, item_id, seq) WHERE type IN ('turn_started', 'turn_ended')` | Turn boundary lookup without scanning all transcript events. |
| `idx_session_attachments_session` | `session_attachments` | `(session_id, created_at)` | Attachment lookup per session. |
| `push_devices_by_owner` | `push_devices` | `(owner_id)` | Push notification fan-out and device cap enforcement. |
| `metric_rollups_bucket` | `metric_rollups` | `(bucket)` | Startup restore and hourly 7-day retention pruning. |
| `task_board` | `agent_tasks` | `(owner_id, status, updated_at)` | Task board sorting and running task counts. |
| `task_page` | `agent_tasks` | `(owner_id, position DESC)` | Cursor-paginated task history. |
| `task_queue` | `agent_tasks` | `(status, position)` | FIFO scheduler dispatch query. |
| `task_session` | `agent_tasks` | `(session_id, status)` | Per-session next-queued task lookup. |
| `one_running_task` (unique) | `agent_tasks` | `(session_id) WHERE status = 'running'` | Guarantees at most one running task per session. |

## Encryption and key rotation

Sensitive tokens and secrets in SQLite use AES-256-GCM with keys derived via HKDF-SHA256 from `MOBIUS_SERVER_SECRET_TOKEN` using distinct domain-separation labels:

- **`git_connections.sealed_token`**: binds associated data (`AAD`) to `owner_id`, `provider`, `id` and `host`.
- **`secrets.sealed_value`**: binds `AAD` to `owner_id`, `scope`, `scope_id` and `name`.

Row-bound `AAD` prevents copying ciphertext from one row or account into another. Run `mobius rekey-agent-creds` to rotate `MOBIUS_SERVER_SECRET_TOKEN`; it reseals `git_connections`, `secrets` and the LLM credential file together.

## Retention and pruning

Background jobs keep unbounded tables in check without manual intervention:

| Data | Retention rule | Cadence |
| --- | --- | --- |
| `metric_rollups` | Deletes buckets older than 7 days (`monitoring.Retention`). | Hourly (`monitoring.Collector.Run`) |
| `sessions` and `refresh_history` | Deletes sessions past `expires_at` and sessions revoked more than 7 days ago (`refresh_history` cascades). | Startup and hourly (`app.runDatabaseRetention`) |
| `agent_tasks` | Deletes terminal tasks (`done`, `failed`, `cancelled`) last updated more than 30 days ago; keeps `queued` and `running` tasks. | Startup and hourly (`app.runDatabaseRetention`) |
| `push_devices` | Keeps the 20 most recently updated tokens per account on registration and forgets tokens Expo reports as `DeviceNotRegistered`. | On register and push delivery |

## Migrations and verification

Add schema changes as new timestamped Goose SQL files in `apps/server/migrations/` and leave `20261216000001_initial.sql` unchanged after release. Run `make server-check` and `cd apps/server && CGO_ENABLED=1 go test -race -count=1 ./...` after modifying migrations or store code.
