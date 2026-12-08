# Project sandboxes

A project owns its persistent workspace and can have one sandbox record in SQLite. The sandbox owns the project image reference and the runtime container. Project creation can finish before a sandbox exists. Initializing a sandbox creates a pending record. Startup requires a provisioned image, and the customization pipeline will be added in a later milestone.

## Enable Docker integration

1. Start Docker and run `make sandbox-base` from the repository root to build `mobius/base:v1`.
2. Set `MOBIUS_SANDBOX_ENABLED=true` for the native server. Run it on the same host as Docker so the daemon can mount the project workspace at its local path.
3. Run `make dev-backend`. At startup Mobius reconciles sandbox records with containers identified by project labels. Containers start on demand through the sandbox manager.

New runtime containers have a default limit of 2 CPUs, 2 GiB of memory and 512 process IDs. Override individual defaults with `MOBIUS_SANDBOX_LIMITS`. For example, `{"cpus":1,"memory_bytes":1073741824,"pids":256}` applies to newly created containers.

## Images, workspaces and recovery

The base image includes Ubuntu 24.04, the Mobius Runner, OpenCode, Git and basic build tools. Project image tags follow `mobius/project/<project-id>:v1`. Docker starts a runtime named `mobius-project-<project-id>` using the immutable image ID stored in SQLite.

The container mounts only `projects/<project-id>/workspace` at `/workspace`. Project logs, credentials, profiles, the database and server configuration stay outside the mount. The runtime uses a non-root UID and GID that can write to the workspace. Recreating a container preserves the workspace.

The SQLite migration preserves project metadata and copies each project's existing image pin into its sandbox record. Projects that shared an image retain that image ID. Legacy environment images, containers and Docker volumes remain available in Docker. The old launch route stored its files in a Docker volume, so copy any files you still need from that volume into the project workspace before using them in the new runtime.

`make test-sandbox` builds the base image and exercises runtime health, ownership, startup concurrency, recovery and workspace persistence against Docker.
