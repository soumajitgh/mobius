# Sandbox provisioning implementation

Mobius prepares a project-specific Docker image from a Git commit and an owner-scoped LLM profile. The native CLI runs provisioning in the foreground. OpenCode inspects the project and installs tools. Go controls the Docker lifecycle, the validation suite, the retry budget, and the image pin. See [Project sandboxes](./features/project-sandboxes.md) for the operator commands.

## Component boundaries

| Component | Responsibility |
| --- | --- |
| `server/cmd/mobius/project.go` | Opens the native data directory, loads the onboarded owner and LLM profile service, and starts provisioning. `create-project` creates the project first and prints its ID before the build. `provision-project` retries an existing project. |
| `server/internal/project/repository.go` | Initializes or clones the repository, resolves its current commit, and materializes snapshots from Git objects. |
| `server/internal/gitprovider/` | Stores one encrypted access token per owner and Git provider, verifies the token type and required scopes with the provider API, and supplies a repository-scoped authorization header. GitHub on `github.com` is the only supported provider. |
| `server/internal/sandbox/provisioner.go` | Serializes builds, coordinates candidate creation and repair, publishes the image, and reconciles interrupted runs. |
| `server/internal/sandbox/builder/` | Maps the profile to OpenCode configuration, embeds the prompts, and validates the builder's structured handoff. |
| `server/internal/runner/builder.go` and `server/internal/opencode/` | Start the authenticated OpenCode server inside the builder and use its V2 session API. The normal runtime runner continues to use ACP. |
| `server/internal/sandbox/validator.go` and `server/internal/sandbox/docker/` | Create isolated containers, audit the builder filesystem, commit candidates, and run probes against a fresh container. |

## Repository and build inputs

The native process uses Git to clone over HTTPS. A new checkout is staged on the same filesystem and moved into the persistent repository directory after Git succeeds. An existing checkout is reused on retry. Its configured origin and any explicitly requested branch must match the project. Reprovisioning uses the current checked-out commit. Updating the checkout to a newer revision is a separate Git operation.

For private repositories, Mobius matches the remote host to a supported provider and uses the owner's saved token for it. The token is sealed in SQLite with a key derived from `MOBIUS_SECRET_TOKEN`, and `mobius rekey-agent-creds` reseals it with the LLM credentials. Before cloning, Mobius checks that the token can read the repository. Git receives the authorization header through environment configuration scoped to the repository URL. The token is absent from the command line, the stored remote URL and `.git/config`, and it stays outside the builder. Without a repository URL, Mobius initializes an empty Git repository with the requested branch or `main`.

```text
projects/<project-id>/
├── workspace/
│   ├── repository/
│   └── worktrees/
├── data/builder/run-*/       temporary build inputs and validation checkouts
└── logs/provisioning.log    build stages, attempt numbers and failed checks
```

Mobius reads tracked files from the selected commit into a separate checkout for the builder. The checkout is mounted read-only at `/source`. Each validation round receives its own writable checkout under `/workspace/repository`. This keeps build and validation changes away from the persistent working tree.

## OpenCode session and prompts

Mobius resolves the selected model and connection through the existing owner-scoped profile service. The adapter maps the provider, model, compatible endpoint and applicable inference settings to OpenCode configuration. It supports API-key profiles and compatible endpoints, including a reachable Ollama endpoint. OAuth profiles are outside the supported provisioning inputs.

The base image pins OpenCode 2.4.5. The builder runner starts its authenticated HTTP server on container loopback. The builder input directory is mounted read-only and carries the per-build password, provider key, configuration and current prompt. The runner supplies the provider key to the OpenCode process. The builder's home and session database are on a disposable Docker volume, which also preserves the session ID across builder restarts during repair.

The embedded Markdown prompts live in `server/internal/sandbox/builder/prompts/`.

- `system.md` defines repository inspection, dependency and tool selection, installation boundaries, non-root smoke testing, and the structured response.
- `setup.md` begins the first turn with the source path and JSON data containing the project description, setup notes, and commit.
- `repair.md` adds bounded diagnostics to the existing session and asks for a targeted correction. Diagnostics include failed probe names, working directories, expected behavior, exit codes, and captured output.

The first handoff can propose tool-version checks and project commands as argument arrays with repository-relative directories and optional expected output. Go validates this handoff and freezes the accepted checks for subsequent rounds. The builder has up to 40 steps per turn.

## Candidate creation and validation

1. Resolve `mobius/base:v1` to an immutable Docker image ID. Create a temporary builder with CPU, memory, and PID limits. Check OpenCode readiness, runner communication, Git, and source access.
2. Run the builder turn, then stop the container. Audit the exported filesystem from the host for known credential values and prohibited filenames. Compare the runner checksum against the base filesystem before committing the candidate.
3. Commit to `mobius/candidate/<project-id>:attempt-<n>`. Inspect the candidate to verify its runtime user, entrypoint, working directory, command, and environment.
4. Start a fresh container from the candidate. Check normal runner readiness, the runner checksum, shell exit-code propagation, Git, non-root execution, and workspace writes. Run the project probes in the disposable checkout.

| Repository evidence | Built-in validation |
| --- | --- |
| `go.mod` | Toolchain and module download are required. Build and test results are advisory. |
| `package.json` and JS lockfiles | Node and relevant package-manager versions. npm and pnpm lockfiles also trigger installs with lifecycle scripts disabled. |
| Python manifests, Maven or Gradle files, and Cargo manifests | Python, Java, and Rust toolchain probes as applicable. |
| Accepted builder handoff | Additional required version and project-specific probes. |

Required project check failures can trigger up to three repairs after the first candidate. Two consecutive rounds with identical failed check names and exit codes end the run early. The deadline is 30 minutes overall and five minutes per validation round. Infrastructure failures stop provisioning. The builder remains stopped while the validator runs.

## Publication and recovery

The provisioner holds a filesystem lock at `projects/.provision.lock` for one build per Mobius data directory. SQLite tracks the build stage separately from runtime status. A rebuild stops and discards an existing runtime container before starting the builder. Its persistent workspace stays on disk.

On success, Mobius tags the validated image as `mobius/project/<project-id>:v1` in the local Docker Engine. The sandbox record stores the immutable image ID and base image ID, the profile ID, the repository commit, the repair count, the validation JSON, and the publication timestamp. Runtime creation uses the stored image ID and mounts the persistent workspace as a non-root user.

The attempt ends with `ready`, `unhealthy`, `failed`, or `cancelled`. The latest failure goes into `last_error`. A failed or cancelled rebuild preserves the preceding published image and its validation metadata. Cleanup removes temporary containers, the builder volume, candidate tags, and per-run files. Recovery uses Docker labels and reconciles the final tag against the image pin in SQLite after an interrupted process.

## Trust and verification

This pipeline is designed for trusted repositories on a single-user installation. Use a restricted provider key. The builder runs as root inside its container and can access the temporary credentials. The filesystem audit checks for known values and filenames. It cannot establish that a credential was never copied in another form or sent over the network.

`make test-sandbox` runs the Docker lifecycle and provisioning tests. The provisioning test uses the pinned OpenCode server with a local model fixture. It exercises an actual tool installation during repair after a fresh validator catches a missing executable. It also checks that failed and cancelled rebuilds preserve the prior image, temporary containers are removed, and the runtime can still launch. Unit tests cover token storage, host matching and the GitHub API checks. Live provider authentication and private GitHub cloning require separate verification.
