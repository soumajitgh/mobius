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
| Database | GORM 1.31.2, GORM SQLite driver 1.6.0, go-sqlite3 1.14.53 and Goose 3.30.2 |
| Server web and reload | templ 0.3.960 (CLI and runtime), Tailwind CSS and CLI 4.3.5, Basecoat UI 1.3.0, HTMX 2.0.8, Air 1.63.0 |
| Event transport and validation | coder/websocket 1.8.15 |
| Mobile API tool | openapi-typescript 7.13.0 |

[Go releases](https://go.dev/doc/devel/release) · [Node.js 24.15.0](https://nodejs.org/en/blog/release/v24.15.0) · [Expo SDK 58](https://docs.expo.dev/versions/v58.0.0/) · [Expo starter](https://docs.expo.dev/more/create-expo/)

### Platform prerequisites

- On macOS or Linux, put the exact Go and Node toolchains on your PATH. With nvm, run `nvm install` and `nvm use` from the root. If your Go version manager exports `GOROOT`, ensure it points to the selected installation.
- Install and start Docker Engine on the host that runs the server. Mobius builds and runs every project in a Docker sandbox and does not start without Docker. Run `make sandbox-base-pull` once to fetch the published sandbox base image, or `make sandbox-base` to build it locally. See [Sandbox base image](../features/project-sandboxes.md#sandbox-base-image).
- Install a C compiler for native server builds and tests. SQLite compiles through cgo. The Docker builder installs its compiler separately.
- On Windows, use WSL2 for the Make workflow. Keep the checkout in the Linux filesystem and use an Android emulator or device that can reach the services. Configure Windows/WSL networking and port forwarding as needed.
- Android emulator development requires Android Studio/SDK, an AVD and `adb` on your PATH. Boot the emulator, then use `make dev-android` with the backend running.
- iOS Simulator development requires macOS, compatible Xcode and an installed simulator runtime. Boot a simulator, then use `make dev-ios` with the backend running.
- Use [Expo Go for SDK 58](https://expo.dev/go) on the emulator, simulator or device. The optional container workflow requires Docker with Compose 2.22 or later.

`make setup` verifies tools, runs `go mod download` and `npm ci` for Expo and server web assets, and copies missing env templates. It preserves existing env files. Use `make dev` in an interactive terminal. If terminal input or process control is unavailable, run `make dev-backend` and `make dev-mobile` in separate terminals.

## Environment and networking

| Input | Behavior |
| --- | --- |
| Root `.env` | Compose interpolation, `.env` when running from the repository root, and fallback values when running from `server/` for keys absent or empty in `server/.env`. |
| Server `.env.example` and local `server/.env` | Loaded automatically when present in `server/` by the Go server and migration CLI. Exported process environment variables take precedence, for example `HOST=127.0.0.1 PORT=8090 LOG_LEVEL=debug make dev-backend`. |
| `HOST` | Hostname or unbracketed IP. Defaults to `127.0.0.1`. Set a specific private LAN address or explicitly use `0.0.0.0` for device access. The connectivity demo is public. Administrator routes require sign-in. Keep the listener on trusted local networks, away from the public internet. |
| `PORT` | Defaults to `8080`. Set the same port in the mobile API origin. The combined launcher probes `HOST` and `PORT` from the shell environment. |
| `EVENT_RETENTION` | Number of retained system events, from 1 to 256. Default 256. |
| `APP_ENV` | Zap writes plain-text logs to stderr. `development` enables compact timestamps, space-separated output, color-coded log levels, and single-line HTTP request logs, and is included in `server/.env.example` as well as set by `make dev` and `make dev-backend`. Other values and direct runs with the variable unset use uncolored ISO8601 output. |
| `LOG_LEVEL` | `debug`, `info` (default), `warn` or `error` |
| `MOBIUS_DATA_DIR` | Absolute directory for `db/mobius.db` and its SQLite sidecars. Direct runs default to `~/.mobius`, root Make dev targets use the checkout’s `.mobius/`, and Compose uses `/var/lib/mobius`. |
| `MOBIUS_DEV_ROOT_EMAIL`, `MOBIUS_DEV_ROOT_PASSWORD` | Optional development-only root administrator credentials (`min 8` characters for password) synced into the database on every startup when `APP_ENV=development`. Creates or restores the admin user and updates its password on change; ignored in production. |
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

Air rebuilds the server when Go, templates, CSS or embedded SQL migrations change. Refresh the browser after Air restarts the server. `make web-watch` is available for standalone CSS work. Stop it before running Air's asset build to avoid concurrent writes.

`make build-backend` emits `server/bin/mobius`. `make build-mobile` exports Android and iOS JavaScript and assets into `mobile/dist/android` and `mobile/dist/ios`. JS export validates bundling. Native compilation, signing and release distribution are separate activities.

Keep generated `mobile/android/` and `mobile/ios/` ignored while native projects are reproducible from Expo configuration. Revisit the policy if the project adopts native projects that require hand-maintained source. App identifiers and signing require project decisions before native release work.

## Docker and troubleshooting

Use `make dev-compose` to build and run the server and sandbox runner with Compose Watch. Compose binds the server port to host loopback and stores SQLite in the `mobius_data` volume. [Compose development and storage](https://github.com/soumajitgh/mobius/blob/main/infra/README.md)

Use `make backend-image` to build `mobius-backend:local`. The image contains a statically linked server and runs as UID/GID `65532:65532`. Export `MOBIUS_SECRET_TOKEN` and mount a named volume to run the image locally.

```sh
docker run --rm -e MOBIUS_SECRET_TOKEN -e APP_ENV=development \
  -p 127.0.0.1:8080:8080 -v mobius-local-data:/var/lib/mobius mobius-backend:local
```

`make clean` removes build and coverage output. To compile directly from the tracked generated files, run `CGO_ENABLED=1 go build -mod=readonly ./cmd/mobius` from `server/`.

- If the backend fails to bind, check for another listener and use a free `PORT` with the corresponding mobile URL.
- If the app loads but shows an API error, check the URL from the target network and try `curl -fsS http://127.0.0.1:8080/healthz` on the host.
- If Expo reports an incompatible runtime, install an Expo Go version that supports SDK 58.
