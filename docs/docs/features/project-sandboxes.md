# Project sandboxes

A project owns its persistent workspace and can have one sandbox record in SQLite. The sandbox owns the project image reference and the runtime container. The admin dashboard or the native CLI creates the project, prepares its repository, and publishes a validated image to the local Docker Engine. The runtime starts on demand.

## Prepare Docker

Mobius requires Docker Engine. The server connects to it at startup and does not start without it.

1. Start Docker and run `make sandbox-base-pull` from the repository root to fetch `mobius/base:v1`. Run `make sandbox-base` instead to build it from source.
2. Run the server natively on the same host as Docker so the daemon can mount each project workspace at its local path.
3. Run `make dev-backend`. At startup Mobius reconciles sandbox records with containers identified by project labels. Containers start on demand through the sandbox manager.

### Sandbox base image

[`docker/base/Dockerfile`](https://github.com/soumajitgh/mobius/blob/main/docker/base/Dockerfile) is the source of truth for the image. The `Publish sandbox base image` workflow builds it for `linux/amd64` and `linux/arm64` on native runners and publishes `ghcr.io/soumajitgh/mobius-base` with two tags:

- `v1` moves to the latest build of that version.
- `v1-<commit>` never changes. Use it to pin or roll back.

To change the image, edit the Dockerfile or the runner code it compiles and open a pull request. The workflow builds both platforms on the pull request and publishes after the merge to `main`. Then run `make sandbox-base-pull` on each server host. Bump `SANDBOX_BASE_VERSION` in the `Makefile` and `BaseImageTag` in `server/internal/sandbox/config.go` together only when the server can no longer run against the previous image.

New runtime containers have a default limit of 2 CPUs, 2 GiB of memory and 512 process IDs. Override individual defaults with `MOBIUS_SANDBOX_LIMITS`. For example, `{"cpus":1,"memory_bytes":1073741824,"pids":256}` applies to newly created containers.

## Create a project from the dashboard

Complete Mobius onboarding and save an LLM profile that uses an API key. To clone private repositories, connect a Git provider first (see the next section).

1. In the admin dashboard sidebar, select **+** next to **Projects**. On a narrow screen, open **Projects** and select **New project**.
2. Choose a repository source. The picker shows a tab for each Git provider you have connected, plus **Public URL**. A provider tab lists the repositories its token can read, most recently pushed first. Type to filter by name or owner, then pick one with the mouse or the arrow keys and Enter. To use any other HTTPS remote, choose **Public URL** and paste it. Without a connected provider, the page asks for a URL directly.
3. Check the project name, which defaults to the repository name. Leave **Branch** empty to use the repository's default branch.
4. Choose the LLM profile that sets up the environment. Profiles that use ChatGPT sign-in are not listed because they cannot build sandboxes. Under **Advanced setup**, you can describe the project and add setup instructions for the agent.
5. Select **Create and build sandbox**.

The project page shows the build as it runs: preparing the workspace, cloning, starting the builder, installing the toolchain, validating and publishing. It refreshes every second. Open **Build details** for the live log, the result and output of each validation check, and the commit, image and container IDs. You can leave the page and come back, because the build runs on the server. The sidebar marks each project as queued, building, ready or needing attention.

The server builds one sandbox at a time, and later builds wait in a queue. **Cancel build** removes a queued build or stops a running one. When a build fails, the page explains the likely cause and offers **Retry build**. The queue lives in server memory, so a restart drops queued builds and stops the running one. The project page then offers to build again.

## Create a project from the CLI

Complete Mobius onboarding and save an LLM profile. Use the same native account, data directory and secret token as the server. The CLI needs Git and access to the local Docker Engine. Use trusted repositories and a restricted provider key. The builder has root privileges inside its container and can read its temporary credentials.

From the repository root, build the CLI with `make build-backend`. If you use the development defaults, point the CLI at the server's data directory.

```sh
export MOBIUS_DATA_DIR="$PWD/.mobius"
server/bin/mobius create-project -name example \
  -repository https://github.com/OWNER/REPO.git -branch main -profile PROFILE_ID
```

Omit `-repository` to initialize an empty project. Omit `-branch` to use the remote default. Supply optional context with `-description` and `-setup`. For a private GitHub repository, first open **Settings > Git providers** in the admin dashboard and select **Add provider**. Choose GitHub and paste a classic personal access token with the `repo` scope. That scope lets Mobius clone now, and it covers pushing branches and opening pull requests when those features arrive. Add the `workflow` scope only if agents should edit GitHub Actions workflows. Mobius verifies the token with GitHub before saving it and refuses fine-grained tokens and tokens without the `repo` scope. Because the `repo` scope reaches every repository the account can access, create the token on an account limited to the repositories Mobius should use. To manage the token from the server instead, set `MOBIUS_GITHUB_TOKEN` and restart. The server verifies it at startup and after onboarding, replaces any token saved in Settings, and shows it as managed by the environment. If GitHub refuses it, the server logs a warning, Settings explains why, and repositories clone without a token. Clear the variable and restart to remove it. During cloning, Mobius uses the saved GitHub token for `https://github.com/` repository URLs and checks that it can read the repository. Repositories on other hosts clone without credentials. GitHub Enterprise Server is not supported.

The command prints the project ID before provisioning. Follow stages in `projects/<project-id>/logs/provisioning.log`, or open the project in the dashboard, which reads the detailed log in `projects/<project-id>/logs/provisioning.jsonl`. A successful run prints the image tag and immutable ID. Interrupt the foreground command with Ctrl-C. To retry the same checkout, run the following command.

```sh
server/bin/mobius provision-project -project PROJECT_ID -profile PROFILE_ID
```

## How a project image qualifies for publication

See the [sandbox provisioning implementation](./sandbox-provisioning.md) for component boundaries, validation rules, and recovery details.

Mobius checks out the current repository commit into a private read-only source mount and configures OpenCode 2.4.5 from the selected profile. The runner starts the authenticated OpenCode HTTP server on container loopback. The builder's system, setup and repair prompts live under `server/internal/sandbox/builder/prompts/`. Its home and session database live in a temporary volume. The persistent project checkout stays outside the builder.

Mobius stops the builder, scans its filesystem for known credentials and sensitive files, verifies runner integrity, then commits a candidate. A fresh container runs the normal runner and project probes as the runtime user against a disposable checkout. Manifest checks and accepted builder tool probes are frozen on the first round. Application test outcomes appear alongside environment checks in the sandbox's validation results.

One build runs per Mobius data directory. Each agent turn has 40 steps. Provisioning allows 30 minutes overall, five minutes per validation round and up to three repairs. Two consecutive rounds with the same failed checks and exit codes end the build early. Repairs resume the original OpenCode session. A failed rebuild retains the prior validated image ID.

API-key profiles support OpenAI, Anthropic, Gemini, OpenRouter and OpenAI-compatible endpoints. An Ollama endpoint must be reachable from inside the container. OAuth profiles are unsupported for provisioning.

## Images, workspaces and recovery

The base image includes Ubuntu 24.04, the Mobius Runner, OpenCode, Git and basic build tools. Project image tags follow `mobius/project/<project-id>:v1`. Docker starts a runtime named `mobius-project-<project-id>` using the immutable image ID stored in SQLite.

The container mounts only `projects/<project-id>/workspace` at `/workspace`. Project logs, credentials, profiles, the database and server configuration stay outside the mount. The runtime uses a non-root UID and GID that can write to the workspace. Recreating a container preserves the workspace.

The SQLite migration preserves project metadata and copies each project's existing image pin into its sandbox record. Projects that shared an image retain that image ID. Legacy environment images, containers and Docker volumes remain available in Docker. The old launch route stored its files in a Docker volume, so copy any files you still need from that volume into the project workspace before using them in the new runtime.

`make test-sandbox` builds the base image and exercises runtime health, ownership, startup concurrency, recovery and workspace persistence against Docker.
