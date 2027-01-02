---
title: Projects
description: List, create, update and delete projects, and pick a project's repository from a connected Git provider.
---

# Projects

A project pairs a Git repository with the setup instructions its coding sessions follow. Each session clones the project's repository on its own branch.

## Listing projects

[`GET /api/v1/projects`](/docs/reference/list-projects) returns active projects. The default sort puts starred projects first and orders each group by most recent activity. Each project includes the following fields.

- `session_count` is the number of sessions in the project.
- `last_activity_at` is when any of its sessions last changed, or `null` when it has none.

A project is ordered by `last_activity_at`, or by its own `updated_at` when that is later, so a project you just created or edited comes first.

[`GET /api/v1/projects/{projectId}`](/docs/reference/get-project) returns one project with the same fields.

To show currently running sessions across all projects, call [`GET /api/v1/sessions`](/docs/reference/list-sessions) with `?filter=active&limit=3`.

## Managing sessions

Sessions live at `/api/v1/sessions`. Send [`PATCH /api/v1/sessions/{sessionId}`](/docs/reference/update-session) with `{"starred":true}` to star a session, `{"starred":false}` to unstar it, or with `title`, `profile_id` or `approval` to update those settings; it returns the updated session. Send [`DELETE /api/v1/sessions/{sessionId}`](/docs/reference/delete-session) to stop the running turn and remove the session, sandbox and workspace; it answers `204 No Content`.

## Choosing a harness

A session runs one harness, the coding agent inside its sandbox, for its whole life: `opencode`, `codex`, `claude` or `antigravity`. Each harness keeps its own conversation memory, which the others cannot load, so the harness cannot change after the session starts.

Pass `harness` to [`POST /api/v1/sessions`](/docs/reference/create-session) to choose the harness. Without it, the session runs the account's default harness. Choose the default under **Default harness** on the **LLM configuration** settings page of the web dashboard, or with [`PATCH /api/v1/account/preferences`](/docs/reference/update-account-preferences) (`{"default_harness": "codex"}`). It starts as `opencode`, and [`GET /api/v1/account/preferences`](/docs/reference/get-account-preferences) returns it alongside the account's default model profile, default Git connection and task execution mode. Changing it does not affect existing sessions. [`PATCH /api/v1/sessions/{sessionId}`](/docs/reference/update-session) does not accept `harness`.

| Harness | LLM profiles it runs | Approval policies |
| --- | --- | --- |
| `opencode` | API key profiles from every supported provider | `auto`, `ask` |
| `codex` | OpenAI API key profiles without a temperature or an output limit | `auto` |
| `claude` | Anthropic API key and Claude subscription profiles without a temperature or an output limit | `auto`, `ask` |
| `antigravity` | Antigravity subscription profiles, and Gemini API key profiles for the models Antigravity offers, without a temperature or an output limit | `auto`, `ask` |

Codex runs in its full access mode, without its own sandbox, because that sandbox cannot start inside the session container. The session container isolates it instead. For the same reason a Codex session cannot ask before it acts.

## Choosing a model

Use [`GET /api/v1/models`](/docs/reference/list-models) to discover models across active connections. To see one account, call `GET /api/v1/providers/{providerId}/connections/{connectionId}/models`. Each item includes `provider_id`, `connection_id`, the provider's `model` name and supported `thinking_levels`. Use its opaque `id` with `GET /api/v1/models/{modelId}`. A provider outage may leave only saved choices for that connection.

Use [`POST /api/v1/profiles`](/docs/reference/create-llm-profile) to save a configuration. Supply `connection_id` and `model` from the catalog, with an optional `name` and `thinking` level. Read [`GET /api/v1/profiles`](/docs/reference/list-llm-profiles) for saved profiles. If the server cannot reach the provider to check the model during creation, it returns `502 provider_unavailable`. Each profile lists the compatible `harnesses`. Pass its `id` as `profile_id` when starting or updating a session.

Use `PATCH /api/v1/profiles/{profileId}` to change `name`, `thinking` or `starred`. An empty thinking level clears the setting. Set the default with a separate request to account preferences. Use `DELETE /api/v1/profiles/{profileId}` to remove a preset.

When you delete a saved profile or a complete catalog refresh confirms that the provider removed a model, affected sessions return `profile_id: null`. Choose another model with `PATCH /api/v1/sessions/{sessionId}` before sending a message. The server caches successful catalogs for one minute.

Session titles and pull request drafts use the default connection, or another connection when the default is a Claude or Antigravity subscription. Mobius prefers a lightweight model from the provider's curated list, such as OpenAI's `gpt-5-nano`, Anthropic's `claude-haiku-4-5` or Google's `gemini-2.5-flash`. If none of the curated models are available, it uses the account default when available.

A new session without `profile_id` uses the account's default profile when its harness can run it, else the first profile it can run. Set the default profile with [`PATCH /api/v1/account/preferences`](/docs/reference/update-account-preferences) (`{"default_profile_id": "<id>"}`); an `id` that is not one of the account's profiles fails with `404 not_found`. Choosing a profile or an approval policy that the harness cannot run fails with `400 invalid_input`, naming `profile_id` or `approval` in `fields`. A session's `harness` reports its harness (`opencode`, `codex`, `claude` or `antigravity`), and `harness_version` names the harness build that last started, such as `Codex 2.14.1`.

## Session operations

A session keeps the repository URL and Git connection ID from creation. Read both fields directly from the session. The project can change independently.

| Request relative to `/api/v1/sessions/{sessionId}` | Behavior |
| --- | --- |
| `PUT /runtime` | Start the runtime. Read the session to follow its lifecycle. |
| `DELETE /runtime` | Stop the idle runtime and preserve the workspace. A busy session returns 409. |
| `POST /turns` | Send a message, for example `{"text":"Run the tests"}`. Save the returned turn ID. |
| `GET /turns/{turnId}` | Read the turn status. Possible values are `running`, `completed`, `cancelled` and `failed`. |
| `POST /turns/{turnId}/cancel` | Request cancellation of that specific turn. |
| `PATCH /permissions/{permissionId}` | Answer a permission request with `option_id`. |
| `GET /workspace/files`, `GET /workspace/changes` | Inspect the workspace. |
| `POST /git/push`, `POST /git/pull-request` | Start a turn and follow the returned `Location`. |
| `GET /git/pull-request` | Read the current pull request information. |
| `POST /git/pull-request/draft`, `POST /git/pull-request/sync` | Generate a draft or refresh provider metadata. |

Session events use `sequence` and `latest_sequence` in REST and WebSocket responses. Resume from the last persisted sequence with `after`. A zero sequence indicates a transient update.

## Queue follow-ups

Send `POST /api/v1/tasks` with `session_id`, `prompt` and an [Idempotency-Key header](./index.md#collections-and-writes). Use `GET /api/v1/tasks/{taskId}` to follow progress and `POST /api/v1/tasks/{taskId}/cancel` to request cancellation. List tasks newest first with `GET /api/v1/tasks`. Filter by `session_id` or `status` and use `cursor` and `limit` to page through results. The default page size is 30 and the maximum is 100.

Read `GET /api/v1/tasks/queue` for capacity, mode and the reason dispatch is on hold. Change `task_mode` through account preferences.

## Harness updates

Read `GET /api/v1/harnesses/{harnessId}` for version information. Send `POST /api/v1/harnesses/{harnessId}/updates` and poll the returned `Location` for `running`, `completed` or `failed`. The server retains the last 32 manual checks per harness until restart. Use `POST /api/v1/harnesses/{harnessId}/rollback` to restore the previous version when available.

## Listing a project's sessions

[`GET /api/v1/sessions`](/docs/reference/list-sessions) returns sessions across all projects, or for one project when you pass `project_id`, most recently changed first. Each session reports what a list row needs:

- `lifecycle` is `starting`, `working`, `live`, `idle` or `failed`. A failed session explains why in `last_error`.
- `starred` is `true` for sessions pinned under the project.
- `pull_request` is the pull request opened from the session's branch, or `null`.

Four parameters narrow and order the list:

- `project_id` keeps sessions belonging to one project.
- `query` keeps sessions whose title or project name contains the text, ignoring case.
- `sort` is `recent` (most recently changed first, the default), `recent_asc` (least recently changed first), `newest`, `oldest`, `title` or `project`.
- `filter` is `active` (starting or working), `pull_request` (open or draft pull request), `stopped` (neither starting nor working, including failed sessions), `running` (live or working), `starting`, `idle`, `failed` or `starred`.

The response also includes `total` (the matching session count across pages) and `counts` (`all`, `running`, `starting`, `idle` and `failed`).

For a project overview, request each filter with a small `limit`, such as `?project_id=$PROJECT_ID&filter=active&limit=3`.

## Pagination

Read both lists from `data.items`. Project lists support `query` for name search, `starred` for pin state and `sort` values `recent`, `newest`, `oldest` and `name`. Pass `limit` to set the page size, up to 100; projects default to 50 per page and sessions to 30. When more results remain, the response's `data.next_cursor` is a string: pass it back as `cursor` to read the next page. On the last page `next_cursor` is `null`.

```bash
curl "http://127.0.0.1:8080/api/v1/sessions?project_id=$PROJECT_ID&limit=20&cursor=$NEXT_CURSOR" \
  -H "Authorization: Bearer $ACCESS_TOKEN"
```

Send the same `query`, `filter` and `sort` with each cursor; a cursor made under another `sort` fails with `400 invalid_cursor`. A cursor marks a position in the list, not an offset, so new items do not shift later pages. An item that changes while you page can move ahead of the cursor and appear twice, so deduplicate by `id`, and refresh from the first page to see the latest order. A cursor the server cannot read fails with `400 invalid_cursor`.

## Creating a project

[`POST /api/v1/projects`](/docs/reference/create-project) creates a project. Every field is optional, but a project needs a name:

```bash
curl http://127.0.0.1:8080/api/v1/projects \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"repository_url":"https://github.com/octocat/website.git","default_branch":"main","setup_instructions":"npm ci"}'
```

- `repository_url` must be a credential-free HTTPS Git URL. Private repositories authenticate with the token of a connected Git provider, never with credentials in the URL. Omit it for a project that starts from an empty repository.
- When `name` is omitted, it is the repository name from `repository_url`, here `website`.
- `default_branch` is the branch sessions start from. Leave it empty for the repository's default branch.
- `sandbox_image` names the sandbox image the project's sessions run. Leave it empty for the Mobius base image. See [Choosing a sandbox image](#choosing-a-sandbox-image).

The response is `201 Created` with the project and a `Location` header. Invalid fields come back as `invalid_input` with `fields`; see [Errors](./errors.md#projects-and-git).

## Choosing a repository

1. Call [`GET /api/v1/providers/connections?category=git`](/docs/reference/list-provider-connections). Show the connection name, `git.login` and `git.host` so users can distinguish accounts on the same provider.
2. Call [`GET /api/v1/providers/{providerId}/connections/{connectionId}/repositories`](/docs/reference/list-git-repositories) for the chosen account. Use `query` to search or omit it to list recently updated repositories.
3. Create the project with the connection's `id` as `git_connection_id`, the repository's `clone_url` as `repository_url` and its `default_branch`.

Send `"git_connection_id": null` for anonymous access. When you omit the field on creation, Mobius uses the default connection if it matches the repository host. Otherwise it uses the only usable match, or anonymous access if there are none. If several connections match without a matching default, the server returns `409 git_connection_required`.

When you edit a project with a repository, omitting the field keeps its selection. To change hosts, include a matching connection ID or `null`. Clearing the repository clears the selection. Each session keeps the repository URL and connection it started with, even after the project or account default changes.

## Choosing a sandbox image

Each session runs in its own sandbox container, started from the Mobius base image `mobius/base:v1`. A project that needs system packages can run its sessions in an image built from the base image instead. The server administrator builds each image on the Docker host and offers it by name in `MOBIUS_SERVER_SANDBOX_IMAGES`; see [Give a project its own sandbox image](../guides/sandbox-image.md).

[`GET /api/v1/sandboxes/images`](/docs/reference/list-sandbox-images) lists the images the server offers, ordered by name:

```bash
curl http://127.0.0.1:8080/api/v1/sandboxes/images -H "Authorization: Bearer $ACCESS_TOKEN"
```

```json
{
  "data": {"items":[{"available":true,"name":"postgres","reference":"mobius-postgres:1"},{"available":false,"name":"ruby","reference":"registry.example.com/team/mobius-ruby:3.3"}]}
}
```

- `name` is the value to send as the project's `sandbox_image`.
- `reference` is the Docker image the server runs for that name.
- `available` is `true` when the image is on the server's Docker host and built from the base image. A session cannot start in an image that is not available.

The list is empty when the server offers no images. A project always reports `sandbox_image`: the name it chose, or `""` for the base image.

Set `sandbox_image` when you create or update a project. A name the server does not offer fails with `400 invalid_input` and `"sandbox_image":"invalid"`; a name longer than 63 characters fails with `"sandbox_image":"max"`. Send `""` to return to the base image. The server accepts a name whose image is not available, so you can choose an image before the administrator builds it.

A new image applies to each session the next time its sandbox starts. The server then replaces the session's container: the session keeps its clone, its home directory and the project's tool cache, and loses everything else in the old container. When the image cannot run, the session fails to start and explains why in `last_error`. That also happens when the administrator removes the name from `MOBIUS_SERVER_SANDBOX_IMAGES` after the project chose it; the project keeps the name until you change it.

To install language runtimes such as Node.js or Python, a project does not need its own image: see [Install a project's toolchain](../guides/toolchain.md).

## Updating and deleting

[`PATCH /api/v1/projects/{projectId}`](/docs/reference/update-project) changes only the fields sent and returns the updated project. Send an empty string to clear an optional field; `name` cannot be cleared. A new `repository_url` or `default_branch` applies to sessions created afterwards.

Send `{"starred": true}` to star a project, pinning it to the top of the default project list, or `false` to unstar it. Starring does not change `updated_at`.

[`DELETE /api/v1/projects/{projectId}`](/docs/reference/delete-project) deletes the project's sessions, with their sandboxes and clones, then removes the project. It answers `204 No Content`.
