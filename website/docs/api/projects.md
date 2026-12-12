---
title: Projects
description: List, create, update and delete projects, and pick a project's repository from a connected Git provider.
---

# Projects

A project pairs a Git repository with the setup instructions its coding sessions follow. Each session clones the project's repository on its own branch.

## Listing projects

[`GET /api/v1/projects`](/docs/reference/list-projects) returns every active project, oldest first. Each project carries what a project list needs:

- `session_count` is the number of sessions in the project.
- `last_activity_at` is when any of its sessions last changed, or `null` when it has none.

[`GET /api/v1/projects/{projectId}`](/docs/reference/get-project) returns one project with the same fields.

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

The response is `201 Created` with the project and a `Location` header. Invalid fields come back as `invalid_input` with `fields`; see [Errors](./errors.md#projects-and-git).

## Choosing a repository

To offer a repository picker instead of a URL field:

1. [`GET /api/v1/git/sources`](/docs/reference/list-git-sources) lists the Git providers the server can browse. `connected` says whether the account has a usable token for each one. Tokens are connected from the dashboard's settings, not through the API.
2. [`GET /api/v1/git/sources/{provider}/repositories`](/docs/reference/list-git-repositories) searches a connected provider's repositories, best match first. Without `query` it lists recently updated repositories. Debounce search as the user types: the server calls the provider on every request.
3. Create the project with the chosen repository's `clone_url` as `repository_url`, and its `default_branch`.

A provider without a usable token answers `409 git_provider_not_connected`.

## Updating and deleting

[`PATCH /api/v1/projects/{projectId}`](/docs/reference/update-project) changes only the fields sent and returns the updated project. Send an empty string to clear an optional field; `name` cannot be cleared. A new `repository_url` or `default_branch` applies to sessions created afterwards.

[`DELETE /api/v1/projects/{projectId}`](/docs/reference/delete-project) deletes the project's sessions, with their sandboxes and clones, then removes the project. It answers `204 No Content`.
