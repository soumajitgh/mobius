# Development

## Toolchain

| Tool | Version |
| --- | --- |
| Go | 1.27.4, recorded in `.go-version`, `server/go.mod` and the Docker builder |
| Node.js and npm | 24.15.0 LTS with bundled npm 11.12.1, recorded in `.nvmrc` and `mobile/package.json` |
| Expo starter | `create-expo-app@5.0.0` with `expo-template-default@58.0.36` |
| Mobile runtime | Expo SDK 58 (`expo@58.1.0`), Expo Router 58.0.33, React Native 0.88.1, React 19.3.0 |
| TypeScript | 5.9.3, within the OpenAPI generator’s supported peer range. Expo Doctor’s TypeScript version check is excluded explicitly |
| Go API tools | Chi 5.5.0, oapi-codegen 2.9.0 and kin-openapi validator 0.153.0 |
| Go API runtime | oapi-codegen/runtime 1.7.0 and UUID 1.6.0 |
| Database | GORM 1.31.2, GORM SQLite driver 1.6.0, go-sqlite3 1.14.52 with SQLite 3.53.4, and Goose 3.30.2 |
| Server web and reload | templ 0.3.960 (CLI and runtime), Tailwind CSS and CLI 4.3.5, Basecoat UI 1.3.0, HTMX 2.0.8, Air 1.63.0 |
| Event transport and validation | coder/websocket 1.8.15 |
| Mobile API tool | openapi-typescript 7.13.0 |

[Go releases](https://go.dev/doc/devel/release) · [Node.js 24.15.0](https://nodejs.org/en/blog/release/v24.15.0) · [Expo SDK 58](https://docs.expo.dev/versions/v58.0.0/) · [Expo starter](https://docs.expo.dev/more/create-expo/)

### Platform prerequisites

- On macOS or Linux, put the exact Go and Node toolchains on your PATH. Install a C compiler such as Clang or GCC for the SQLite driver. With nvm, run `nvm install` and `nvm use` from the root. If your Go version manager exports `GOROOT`, ensure it points to the selected installation.
- On Windows, use WSL2 for the Make workflow. Keep the checkout in the Linux filesystem and use an Android emulator or device that can reach the services. Configure Windows/WSL networking and port forwarding as needed.
- Android emulator development requires Android Studio/SDK, an AVD and `adb` on your PATH. Boot the emulator, then use `make dev-android` with the backend running.
- iOS Simulator development requires macOS, compatible Xcode and an installed simulator runtime. Boot a simulator, then use `make dev-ios` with the backend running.
- Use [Expo Go for SDK 58](https://expo.dev/go) on the emulator, simulator or device. The optional container workflow requires Docker with Compose 2.22 or later.

`make setup` verifies tools, runs `go mod download` and `npm ci` for Expo and server web assets, and copies missing env templates. It preserves existing env files. Use `make dev` in an interactive terminal. If terminal input or process control is unavailable, run `make dev-backend` and `make dev-mobile` in separate terminals.

## Environment and networking

| Input | Behavior |
| --- | --- |
| Root `.env` | Compose interpolation only |
| Server `.env.example` and local `server/.env` | Reference values. Set overrides in the process environment, for example `HOST=127.0.0.1 PORT=8090 LOG_LEVEL=debug make dev-backend`. |
| `HOST` | Hostname or unbracketed IP. Defaults to `127.0.0.1`. Set a specific private LAN address or explicitly use `0.0.0.0` for device access. The connectivity demo is public. Administrator routes require sign-in. Keep the listener on trusted local networks, away from the public internet. |
| `PORT` | Defaults to `8080`. Set the same port in the mobile API origin. The combined launcher probes the configured host and port. |
| `EVENT_RETENTION` | Number of retained system events, from 1 to 256. Default 256. |
| `APP_ENV` | Zap writes plain-text logs to stderr. `development` color-codes the log levels and is the default for `make dev` and `make dev-backend`. Other values and direct server runs with the variable unset use uncolored output. |
| `LOG_LEVEL` | `debug`, `info` (default), `warn` or `error` |
| `MOBIUS_DATA_DIR` | An absolute directory on local persistent storage. `make dev` and `make dev-backend` default to `.mobius/` in the checkout. Direct binary runs default to `~/.mobius` when unset. Compose uses `/var/lib/mobius`. The file is `db/mobius.db` under that directory. |
| `mobile/.env` | Expo reads `EXPO_PUBLIC_API_URL` at bundle time. Set an explicit HTTP or HTTPS origin. Public Expo variables must contain no secrets. |

| Client | Example value for `EXPO_PUBLIC_API_URL` |
| --- | --- |
| iOS Simulator | `http://127.0.0.1:8080` |
| Android Studio emulator | `http://10.0.2.2:8080` |
| Physical device | `http://<development-machine-LAN-IP>:8080` |

Restart Metro and reload the app after editing the URL. For a physical device, place the phone and host on a trusted LAN and run `HOST=0.0.0.0 make dev`. Allow access to the backend port only from the development network. Metro connectivity delivers the app bundle. The app independently connects to the configured API origin.

Check the actual target client when using local HTTP. If the OS or client blocks cleartext, use trusted local HTTPS or narrowly scoped development-only native settings in a development build. The native client requires a reachable API origin. Cross-origin Expo web hosting is outside this demo.

If Android lists a Local network permission for Expo Go, allow it in the emulator's app settings. On the Android 17 test AVD, Metro loaded while requests to `10.0.2.2` timed out until Expo Go had local network access. Tap Retry after allowing access.

## Generation and builds

1. Edit `api/openapi.yaml` for REST or the source templates and CSS for the dashboard. Admin pages share the Basecoat Vega layout, which always uses dark mode.
2. Run `make generate`. The Go target validates OpenAPI, generates the Chi binding and templ Go files, then bundles Basecoat with Tailwind and copies HTMX and the asset licenses. The mobile target generates TypeScript from the same OpenAPI contract.
3. Track generated artifacts and run `make generate-check`. The check compares regeneration to the starting files and detects missing, untracked or stale artifacts.
4. Run `make server-check` for server-only checks or `make check` for the full suite including Expo Doctor and both platform bundles. Expo Doctor uses Expo's package metadata service. A fresh set of changes with new generated paths needs those paths in the Git index for drift verification.

Air rebuilds when Go, templates, CSS, or SQL migrations change. Refresh the browser after Air restarts the server. `make web-watch` is available for standalone CSS work. Stop it before running Air's asset build to avoid concurrent writes.

`make build-backend` emits `server/bin/mobius`. `make build-mobile` exports Android and iOS JavaScript and assets into `mobile/dist/android` and `mobile/dist/ios`. JS export validates bundling. Native compilation, signing and release distribution are separate activities.

Keep generated `mobile/android/` and `mobile/ios/` ignored while native projects are reproducible from Expo configuration. Revisit the policy if the project adopts native projects that require hand-maintained source. App identifiers and signing require project decisions before native release work.

## Docker and troubleshooting

Use `make dev-compose` to build and run the server with Compose Watch. The HTTP port binds to loopback and the `mobius_data` volume persists SQLite. [Compose development and PostgreSQL cutover](../infra/README.md)

Use `make backend-image` to build `mobius-backend:local` from the repository root context. To test it locally, export `MOBIUS_SECRET_TOKEN` and run the following command. The image statically links SQLite into the server and runs as UID/GID `65532:65532` in a scratch image.

```sh
docker run --rm -e MOBIUS_SECRET_TOKEN -e APP_ENV=development \
  -p 127.0.0.1:8080:8080 -v mobius-local:/var/lib/mobius mobius-backend:local
```

Compile from the tracked generated files with `cd server && CGO_ENABLED=1 go build -mod=readonly ./cmd/mobius`. Run the resulting binary from any directory. `make clean` removes `server/bin/`, `mobile/dist/`, and build coverage output.

- If the backend fails to bind, check for another listener and use a free `PORT` with the corresponding mobile URL.
- If the app loads but shows an API error, check the URL from the target network and try `curl -fsS http://127.0.0.1:8080/healthz` on the host.
- If Expo reports an incompatible runtime, install an Expo Go version that supports SDK 58.

## Docker sandboxes

The standalone provider uses a local Linux Docker Engine with API 1.49 or newer. The opt-in integration suite opens the socket directly. The Mobius HTTP server and Compose services keep their existing startup configuration.

| Input | Default |
| --- | --- |
| `MOBIUS_SANDBOX_DEPLOYMENT_ID` | Required. Use a stable identifier unique to this installation on the Engine. The integration suite generates a temporary identifier. |
| `MOBIUS_DOCKER_HOST` | `unix:///var/run/docker.sock`. Set it to the local Engine socket if you use a different location. |
| `MOBIUS_SANDBOX_IMAGE` | `mobius-sandbox:dev`. Build or load the approved image before creating sandboxes. Use an immutable image reference for a shared installation. |
| `MOBIUS_SANDBOX_APPROVED_IMAGES` | Optional comma-separated additional approved image references. |
| `MOBIUS_SANDBOX_PLATFORM` | `linux/amd64`. Set `linux/arm64` for a native ARM64 image. |
| `MOBIUS_SANDBOX_CPU_MILLICORES`, `MOBIUS_SANDBOX_MEMORY_BYTES`, `MOBIUS_SANDBOX_PIDS_LIMIT` | Zero leaves the limit to Engine and the host. A positive setting is the default and maximum for that resource. Unbounded defaults are for trusted development. |
| `MOBIUS_SANDBOX_NOFILE_LIMIT` | `65536` for both the soft and hard file descriptor limits. |
| `MOBIUS_SANDBOX_OPERATION_TIMEOUT`, `MOBIUS_SANDBOX_STOP_TIMEOUT` | `120s` for each operation and `30s` for graceful process exit. |

Run `make test` or `make test-race` for the regular Go suite without Docker. Run `make coverage` for backend and sandbox unit coverage.

Run `make build-sandbox` once and then `make test-sandbox-integration` against the same local Engine. On Docker Desktop, use the socket from `docker context inspect` in `MOBIUS_DOCKER_HOST` if the default socket is unavailable. Set the same image and platform for the build and the suite. The suite verifies that its test-owned containers, networks, and volumes are removed. It retains the shared image.

- `make test-sandbox-security` runs the isolation and resource checks.
- `make test-sandbox-integration SANDBOX_RUN='TestDocker(FailureRecovery|ProviderReinitialization)'` runs the recovery checks.
- `make coverage-integration` writes the combined sandbox coverage report to `server/coverage/sandbox.html`.
- `make test-integration` runs the Docker sandbox integration suite. The regular Go suite covers identity and restart persistence using temporary SQLite files.

The storage provisioner owns the two volumes. Both must be plain local named volumes with `mobius.managed=true`, matching `mobius.deployment.id` and `mobius.workspace.id` labels, and a `mobius.storage.role` label of `workspace` or `session-state`. The session-state volume also needs the matching `mobius.session.id`. Prepare both volumes for UID and GID `10001` and keep them assigned throughout creation and use. The provider mounts them at `/workspace` and `/home/mobius` and preserves them on destroy.

Sandbox specifications default to `NetworkDisabled`, which allows only loopback. Sandboxes use a fixed non-root user and publish no ports. Use the same ID and specification when retrying creation.

### Runner

`make build-runner` writes `server/bin/runner`. `make test-runner` runs the Runner configuration, lifecycle, HTTP API, and client tests. To run independently on loopback, use a throwaway token and a local sandbox identity.

```sh
MOBIUS_RUNNER_TOKEN="$(openssl rand -hex 32)" \
  MOBIUS_SANDBOX_ID=local-runner MOBIUS_SANDBOX_GENERATION=1 make runner
```

| Runner input | Default |
| --- | --- |
| `MOBIUS_RUNNER_PORT` | `8081` |
| `MOBIUS_RUNNER_TOKEN` | Required. Docker generates it from 32 random bytes when it creates a sandbox. |
| `MOBIUS_SANDBOX_ID` and `MOBIUS_SANDBOX_GENERATION` | Required. Use the sandbox's stable ID and current positive generation. |
| `MOBIUS_RUNNER_PROCESS_STOP_TIMEOUT`, `MOBIUS_RUNNER_PROCESS_KILL_TIMEOUT` | `5s` for SIGTERM and `2s` for SIGKILL and verification. Explicit durations must be positive. Up to 90% of the Runner shutdown deadline is available for process cleanup, and omitted settings shrink when necessary. |
| `MOBIUS_RUNNER_SHUTDOWN_TIMEOUT` | `10s`. Docker starts the Runner with enough time to exit before its own stop deadline. |
| `MOBIUS_LOG_LEVEL` | `info`. Also accepts `debug`, `warn`, and `error`. |

The Linux sandbox image starts `/opt/mobius/runner` as UID/GID `10001`. `NetworkDisabled` sandboxes run the Runner on their own loopback interface. For control-plane connectivity, call `sandbox.Service.Provision` with `NetworkPrivate`. The service waits for authenticated readiness and checks the sandbox ID, generation, and API version. Failed provisioning removes the container and private bridge it created and preserves the assigned volumes. A retry of an existing runtime reuses its credential from trusted Docker metadata.

Each `NetworkPrivate` sandbox has its own internal bridge with no published ports. Run the caller on the Linux Engine host or attach a trusted caller to that bridge. A standard internal bridge can reach appropriately bound services on the Engine host via its bridge gateway. The Runner credential authenticates the private HTTP API and is accessible inside its own sandbox.

On macOS, `make test-sandbox-integration` runs the suite in a temporary trusted caller container so it can reach the Runner over the bridge. The test caller uses the Engine socket at `/var/run/docker.sock` by default. Set `MOBIUS_DOCKER_TEST_SOCKET` if the Engine exposes the socket under a different path inside its host. The application sandboxes receive no socket mount. On native Linux the suite uses direct host routing by default.

The Runner starts with an idle process supervisor. `make test-runner` covers the supervisor on Linux, and `make test-sandbox-integration SANDBOX_RUN=TestDockerRunnerStopsManagedProcess` exercises Docker stop with a supervised child. The group cleanup tests require Linux with an init process that reaps orphaned children. On macOS the Runner still serves its private API for local development.

### OpenCode and Runner events

Run `make build-sandbox` for the shared base and `make build-sandbox-opencode` for the OpenCode derivative. `MOBIUS_SANDBOX_BASE_IMAGE` and `MOBIUS_OPENCODE_SANDBOX_IMAGE` override their build tags. The OpenCode target downloads a versioned archive into the ignored `server/bin/` cache and verifies its architecture-specific checksum during the build. Run `make test-sandbox-opencode` with the same platform and image tag to exercise real ACP using a loopback model fixture.

Use `internal/agent.LoadImages` and `Images.Resolve` before passing the selected `SandboxSpec` to provisioning. `Images.ConfigureDocker` adds the selected image and its trusted model environment to the Docker deployment profile. Use an approved image digest for shared deployments. Rotate model credentials by provisioning a new runtime generation.

| OpenCode Runner input | Default or purpose |
| --- | --- |
| `MOBIUS_AGENT_MODEL_BASE_URL`, `MOBIUS_AGENT_MODEL_ID`, `MOBIUS_AGENT_MODEL_API_KEY` | Deployment-owned OpenAI-compatible HTTPS model endpoint and credential. Loopback HTTP supports local fixture tests. |
| `MOBIUS_OPENCODE_PATH` | `/opt/mobius/bin/opencode`. A base image missing this executable still serves the Runner foundation API. |
| `MOBIUS_AGENT_INIT_TIMEOUT`, `MOBIUS_AGENT_SESSION_TIMEOUT` | `30s` each. |
| `MOBIUS_AGENT_CANCEL_TIMEOUT`, `MOBIUS_MAX_TURN_DURATION` | `10s` and `60m`. |
| `MOBIUS_ACP_MAX_MESSAGE_BYTES`, `MOBIUS_RUNNER_EVENT_SPOOL_BYTES` | `4 MiB` per ACP frame and `32 MiB` per generation journal. |
| `MOBIUS_RUNNER_EVENT_DIR` | `/home/mobius/.mobius/events`. Keep it on persistent session storage. |

The Docker private network currently supports Runner connectivity. Live external model calls require an approved egress path. The shipped OpenCode profile permits workspace reading and denies edits, shell commands, and unapproved integrations. The event stream on `/internal/v1/events` uses the per-runtime bearer credential. Consumers resume by generation, source epoch, and the last persisted sequence. Send `/internal/v1/events/ack` only after durable storage commits. Prior generations retain their own journals for recovery.
