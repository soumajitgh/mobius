---
title: Install a project's toolchain
description: Pin the language runtimes and tools a repository needs, and prepare its workspace, so that each session's sandbox has them before the agent starts.
---

# Install a project's toolchain

Pin the runtimes your repository needs, such as Node.js, Python, Go or Rust, in a [mise](https://mise.jdx.dev) configuration file, and every session of the project installs them in its sandbox before the coding agent starts. Add a setup script for the steps that need those runtimes, such as installing dependencies.

## Before you begin

- A project whose sessions clone your repository. See [Projects](../api/projects.md).
- A sandbox image that includes mise. Check the base image on the server's Docker host:

  ```bash
  docker run --rm --entrypoint mise mobius/base:v1 --version
  ```

  If the command fails, rebuild the image with `make sandbox-base` from the Mobius repository.

## Steps

1. Pin the tools in a `mise.toml` file at the root of the repository:

   ```toml
   [tools]
   node = "22"
   python = "3.12"
   ```

   Mobius installs tools when the repository root has one of these regular files: `mise.toml`, `.mise.toml`, `mise.local.toml`, `.mise.local.toml`, `.config/mise.toml`, `.config/mise/config.toml`, `mise/config.toml`, `.mise/config.toml`, a `.toml` file in `.config/mise/conf.d/` or an asdf `.tool-versions` file. A symbolic link does not count. mise does not read `.nvmrc` or `.python-version` by default, so pin those versions in `mise.toml` too.

2. Optional: put the steps that need the tools in `.mobius/setup.sh`:

   ```bash
   #!/usr/bin/env bash
   set -euo pipefail
   npm ci
   python -m venv .venv
   .venv/bin/pip install -r requirements.txt
   ```

   Install Python packages into a virtual environment in the workspace. The Python that mise installs lives in the project's shared [tool cache](#where-the-tools-live), so packages installed into it directly reach every session of the project.

   The script runs with `bash` in `/workspace`, as the non-root owner of the workspace, without `sudo`. It cannot install system packages with `apt-get`: put those in a [project sandbox image](./sandbox-image.md) instead.

3. Commit the files and push them to the branch that sessions start from: the project's `default_branch`, or the repository's default branch when that is empty. A session clones the repository when it first starts, so sessions created before the commit do not have the files.

4. Start a session in the project. Before the agent starts, the session host does the following:

   1. It runs `mise install` in `/workspace` at every start. mise skips tools that are already installed, so a version that the agent pins during the session installs at the next start.
   2. It runs `.mobius/setup.sh` once per sandbox container. A stopped container keeps what the script set up. A replaced container runs the script again. Mobius replaces a container when the project's image is rebuilt or changed, or when the server's CPU or memory limit changes. An update of the Mobius server can also replace it.

   Sessions of one project run `mise install` one at a time, because they share the tool cache. The whole session start, including both steps, must finish within 3 minutes.

## Check the result

Open a terminal in the session's editor, or ask the agent to run the commands, in `/workspace`:

```bash
mise ls --current
node --version
```

`mise ls --current` lists each pinned tool, its installed version and the file that pins it:

```text
node    22.24.0  /workspace/mise.toml  22
python  3.12.16  /workspace/mise.toml  3.12
```

## Where the tools live

Every session of a project mounts the project's tool cache at `/var/lib/mobius-tools`. On the server it is `projects/<project ID>/tools` in the server's data directory (`MOBIUS_SERVER_DATA_DIR`). The first session that pins a tool downloads it, and later sessions of the project reuse it. Sessions of other projects cannot see it.

The sandbox environment points every program at the cache:

| Variable | Value | Effect |
| --- | --- | --- |
| `PATH` | `/var/lib/mobius-tools/mise/shims` before the image's own `PATH` | A pinned tool runs the pinned version. |
| `MISE_DATA_DIR` | `/var/lib/mobius-tools/mise` | mise installs tools in the cache. |
| `MISE_CACHE_DIR` | `/var/lib/mobius-tools/cache` | mise keeps downloads in the cache. |
| `MISE_TRUSTED_CONFIG_PATHS` | `/workspace` | mise reads the repository's configuration without asking to trust it. The sandbox runs the repository's code anyway. |
| `RUSTUP_HOME`, `CARGO_HOME` | `/var/lib/mobius-tools/rustup`, `/var/lib/mobius-tools/cargo` | rustup keeps Rust toolchains in the cache. Binaries from `cargo install` go to `/var/lib/mobius-tools/cargo/bin`, which is not on `PATH`. |
| `HOME` | `/var/lib/mobius-session/home` | Tools keep their own files in the session's home, outside the repository clone. |

A shim finds the version from the mise configuration files in the directory where the command runs and its parent directories. Run pinned tools in `/workspace` or below it. Where no file pins a tool, the shim runs the image's own copy of the tool, if the image has one.

Deleting a project keeps its directory, with its tool cache. To free the space, stop the Mobius server, which stops every session container, and remove the `tools` directory. Each session installs what it pins again at its next start.

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| The session fails with `The toolchain install (mise install) exited with code` and mise's error. | mise could not install a pinned tool. The version may not exist, the download may have failed, or the tool may build from source and lack the libraries its build needs. | Fix the pin and start the session again. The base image has `build-essential` but no other development libraries: add them in a [project sandbox image](./sandbox-image.md). |
| The session fails with `The toolchain install (mise install) did not finish within 3m0s.` | Installing the pinned tools took longer than the session start allows. | Start the session again. mise keeps the tools it finished installing, so the install continues. |
| The session fails with `The sandbox image has no mise`. | The sandbox image was built without mise. | Rebuild the base image with `make sandbox-base`, then rebuild any project image `FROM` it. |
| The session fails with `The session setup script (.mobius/setup.sh) exited with code` and the script's error output. | The setup script failed. | Fix the script. It runs again at the next start, because Mobius records only a successful run. |
| `apt-get` fails in the setup script with a permission error. | The sandbox runs without root. | Install system packages in a [project sandbox image](./sandbox-image.md). |
| A command fails with `No version is set for shim`. | The command runs in a directory that no mise configuration file covers, and the image has no copy of the tool. | Run the command in `/workspace`, or pin the tool in the repository. |
