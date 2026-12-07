# Environment Agent

The Environment Agent builds reusable Docker development environments from a saved LLM profile and a list of required capabilities. Its identifier is `agent/environment`. The feature is opt-in for trusted local development.

## Enable the agent

1. Start Docker and run `make environment-base` from the repository root. This builds `mobius/base:v1` and writes the trusted image ID and runner checksum to `server/bin/environment-base`.
2. Set `MOBIUS_ENVIRONMENT_BASE=bin/environment-base` in `server/.env` and restart the backend with `make dev-backend`. If you run the backend from another directory, use the manifest’s absolute path.
3. Sign in and configure an LLM profile with tool-calling support. The build request must reference a profile owned by the same account as the API access token.

Server-side API key variables such as `OPENAI_API_KEY` attach to the sole Mobius account on onboarding and on startup. Restart after changing a key.

## Build and launch an environment

Send requests with an `Authorization: Bearer <access-token>` header. To start a build, send this JSON body to `POST /api/v1/environments`, replacing `my-profile` with your saved profile ID.

```json
{
  "name": "Java backend",
  "profile_id": "my-profile",
  "requirements": ["java-21", "maven", "postgresql-client"]
}
```

The request returns `202 Accepted`. Its `Location` header points to the version resource. Use the response’s `id` for subsequent requests. The separate `environment_id` groups versions of the same environment.

| Request | Purpose |
| --- | --- |
| `GET /api/v1/environments` | List your environment versions. |
| `GET /api/v1/environments/{id}` | Check the version’s current state and image details. |
| `GET /api/v1/environments/{id}/events?after=0` | Read durable progress events. Pass the last sequence as `after` to continue. |
| `GET /api/v1/environments/{id}/stream` | Follow progress with Server-Sent Events. Reconnect with `Last-Event-ID` or the `after` query parameter. |
| `POST /api/v1/environments/{id}/cancel` | Cancel a build before publication is claimed. |
| `POST /api/v1/environments/{id}/versions` | Build a new version from a ready version. Send the complete set of requirements in the request body. |
| `POST /api/v1/environments/{id}/launch` | Launch a ready version. Send a JSON object with `project_id` set to a UUID. |

A project gets its own persistent Docker volume and stays pinned to the selected version. To try a new version alongside an existing project, launch it with a different project ID.

## What Mobius validates

Eino uses four tools inside the disposable build container to run setup commands, read files, write files, and inspect the environment. The server commits a candidate image and starts a fresh container from its exact image ID. It checks container isolation, the runner checksum and handshake, command execution, workspace writes, Git, and the non-root user. It also runs the checks selected by the request.

| Capability ID | Check |
| --- | --- |
| `git` | Initialize a temporary repository and confirm Git recognizes the worktree. This check runs for every build. |
| `java-21` | Compile a small Java program with JDK 21 and run it with a Java 21 runtime. |
| `maven` | Package a minimal Maven fixture offline. |
| `postgresql-client` | Verify that `psql` and `pg_isready` run. |

Passing candidates become `ready`. If a capability check fails, the agent receives diagnostics and can repair the build. The defaults allow three repairs, four validation rounds, and 30 minutes for the build. Two consecutive matching failures stop the repair loop. Exhausted validation attempts produce `unhealthy`. Infrastructure errors and build timeouts produce `failed`. Use the version’s event history to inspect the outcome.

Set `MOBIUS_ENVIRONMENT_LIMITS` to a JSON object to override the defaults. Supported keys are `repairs`, `rounds`, `iterations`, `minutes`, `command_seconds`, `max_command_seconds`, and `repeat`.

## Source and verification

The Go package lives in `server/internal/agent/environment`. SQLite records versions, build events, and project pins. Docker stores the images and project volumes. Run `make test-environment` against a local Docker daemon to exercise build, repair, publication, and project reuse with a scripted model.
