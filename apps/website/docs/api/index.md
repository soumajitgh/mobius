---
title: API overview
sidebar_label: Overview
description: Base URL, versioning, request format and conventions of the Mobius REST and WebSocket API.
---

# API overview

The Mobius API is the interface the Mobius apps and your own tools use to talk to a Mobius server. It is a JSON REST API with a WebSocket stream for live system events. The contract is the OpenAPI 3 document [`packages/api/openapi.yaml`](https://github.com/soumajitgh/mobius/blob/main/packages/api/openapi.yaml); it is generated from the server's route definitions, and the types of the TypeScript clients are generated from it.

Browse every operation in the [API reference](/docs/reference/mobius-api). A server that runs with `MOBIUS_SERVER_APP_ENV=development` also serves Swagger UI at `/docs`, where you can call its operations, and the contract at `/openapi.json`. These guides cover what the reference does not: how the pieces fit together.

## Base URL

Every Mobius installation serves its own API, so there is no shared host. The base URL is your server's origin:

| Setup | Example base URL |
| --- | --- |
| Local development | `http://127.0.0.1:8080` |
| Phone or emulator on a trusted LAN | `http://192.168.1.10:8080` |
| Production behind a TLS proxy | `https://mobius.example.com` |

Production servers accept only HTTPS. Plain HTTP is enabled only when the server runs with `MOBIUS_SERVER_APP_ENV=development`.

Check that a client can reach the server before it signs in:

```bash
curl http://127.0.0.1:8080/api/v1/system/status
```

```json
{
  "data": {
    "status": "ok",
    "ready": true,
    "version": "0.1.0",
    "started_at": "2026-12-11T08:00:00Z",
    "uptime_seconds": 3600
  }
}
```

## Versioning

Operations live under `/api/v1`. Changes within v1 are normally additive. This redesign includes breaking changes. All JSON successes now wrap the result in `data`, and Auth and Account replace the previous Identity routes without aliases. The [Providers API](./providers.md) replaces the Git and LLM connection routes and agent credentials. Update clients before deploying this server. Build clients that:

- ignore response fields they do not know,
- skip event types they do not know, and
- treat unknown enum values as a generic case.

`/healthz` and `/readyz` sit outside the version prefix for infrastructure probes.

## Requests and responses

- Send JSON request bodies as `application/json`. Request objects reject unknown fields, so do not send extra properties. Upload session image attachments as `multipart/form-data`.
- Successful JSON responses use `application/json` with one top-level field, `data`. Read the result there, including pagination fields such as `data.next_cursor`. Send request bodies directly without a wrapper.
- Responses with `204 No Content` or `304 Not Modified` have no body. Downloads keep their media type. WebSocket frames use the stream protocol.
- Errors use `application/problem+json`. Read `code` and any validation `fields` directly from the problem object. See [Errors](./errors.md).
- Timestamps are UTC RFC 3339 strings, such as `2026-12-11T08:00:00Z`.
- Every response carries an `X-Request-ID` header. Include it when you report a problem; the server logs the same ID.
- API responses send `Cache-Control: no-store`. The monitoring summary sends `Cache-Control: private, no-cache` and supports [conditional requests](./monitoring.md#conditional-requests) instead.

## Collections and writes

Read ordinary collections from `data.items`. Projects, sessions and tasks also return `data.next_cursor`. Keep filters and sort order unchanged as you page. Event journals return `data.events` with a sequence cursor. Monitoring responses use aligned columns. Unknown query names and repeated query parameters return `400 invalid_input`.

A successful create returns `201` and a `Location` header. For work accepted in the background, `202` returns the resource to track and its URL in `Location`. A completed operation without a response body returns `204`.

For session creation, starting a turn, pushing or submitting a pull request, send an optional `Idempotency-Key` of 8 to 80 bytes on the first request. Reuse it for retries. Each server process retains successful results by account and key for ten minutes, up to 1,024 entries per operation. An identical retry receives the original response. A different request with the same key returns `409 idempotency_conflict`. Once the cache fills, requests with new keys receive `503 unavailable` until entries expire. Check existing resources before retrying after expiry, a restart or a switch to another server process.

Task submission requires this header. A task retains its key in storage for its lifetime. An identical retry returns the current task. Use a distinct key for each intended task. The server assigns `X-Request-ID` separately for diagnostics.

Update `default_profile_id` in its own `PATCH /api/v1/account/preferences` request. The model catalog uses separate storage. The other account preferences can change together.

## Migrating existing clients

Paths below are relative to `/api/v1`. Update clients before switching servers.

| Previous API | Current API |
| --- | --- |
| Named collections such as `data.projects` and `data.sessions` | Read `data.items` and retain `next_cursor` when present. |
| `/llm-profiles` | Discover models at `/models` and manage saved configurations at [`/profiles`](./projects.md#choosing-a-model). |
| `git.default` and `default` on Git connection updates | Read `git.is_default` and send `is_default` on updates. |
| `/sandbox-images` | List images at `/sandboxes/images`. |
| Harness `/update` and `/revert` | Use [`/updates` and `/rollback`](./projects.md#harness-updates) under the harness. |
| Task board at `GET /tasks` | Read queue state at `GET /tasks/queue` and page through tasks at `GET /tasks`. |
| `request_id` in task submissions | Send the `Idempotency-Key` header. |
| Session `/start`, `/messages` and `/cancel` | Use [runtime and turn operations](./projects.md#session-operations). Save the turn ID for cancellation. |
| Session `/files`, `/changes`, `/push` and `/pull-request` | Prefix file and change paths with `/workspace` and Git paths with `/git`, including draft and sync. |
| `POST /sessions/{sessionId}/permissions/{itemId}` | Send `PATCH /sessions/{sessionId}/permissions/{permissionId}`. |
| Session event `seq` and `latest_seq` | Read `sequence` and `latest_sequence` over HTTP and WebSocket. |
| Millisecond `after` for metrics | Send RFC 3339 timestamps in `from` (inclusive) and `to` (exclusive). Event cursors still use `after`. |

## Authentication

Most operations need an access token in an `Authorization: Bearer` header. Get one by signing in with email and password or by pairing a device with a code from the dashboard. See [Authentication](./authentication.md).

These operations require no bearer access token: `/healthz`, `/readyz`, system status, system events and the system stream, and setup, sign-in, pairing code exchange, token refresh and password recovery.

## Cross-origin requests

When a browser client (such as the React web dashboard in `apps/web`) runs on a different origin from the API server, configure `MOBIUS_SERVER_CORS_ORIGINS` on the server with a comma-separated list of allowed `http(s)` origins (without paths or wildcards). The server applies the same origin allowlist to HTTP CORS headers, `OPTIONS` preflight requests and WebSocket upgrades. In `MOBIUS_SERVER_APP_ENV=development`, loopback origins (`localhost`, `127.0.0.1` and `[::1]`) are allowed automatically.

## Operation groups

| Group | What it covers |
| --- | --- |
| [System](/docs/reference/system) | Liveness, readiness, process status and the system event journal |
| [Auth](/docs/reference/auth) | Setup, sign-in, pairing, password management, token refresh and authenticated sessions |
| [Account](/docs/reference/account) | Profile, preferences and onboarding progress |
| [Providers](/docs/reference/providers) | Git and LLM provider discovery, connections, repository search and subscription sign-in |
| [Models](/docs/reference/models) | Model discovery by connection |
| [Profiles](/docs/reference/profiles) | Saved model configurations |
| [Sandboxes](/docs/reference/sandboxes) | Available sandbox images |
| [Harnesses](/docs/reference/harnesses) | Installed harness versions, manual updates, rollbacks and auto-update settings |
| [Monitoring](/docs/reference/monitoring) | Host, server and sandbox resource usage |
| [Projects](/docs/reference/projects) | Projects with session counts and last activity |
| [Sessions](/docs/reference/sessions) | Session lifecycle, transcripts, slash commands, workspace files, image attachments, pull requests and web editor launch |
| [Tasks](/docs/reference/tasks) | Queued follow-up tasks across sessions |

## Generated clients

Because the contract is OpenAPI, you can generate a client for most languages. The monorepo provides a shared TypeScript client in `packages/api` (`@mobius/api`), and you can also generate types directly with [openapi-typescript](https://openapi-ts.dev/):

```bash
npx openapi-typescript packages/api/openapi.yaml -o src/api/generated.ts
```

```ts
import createClient from 'openapi-fetch'
import type { paths } from './api/generated'

const api = createClient<paths>({ baseUrl: 'http://127.0.0.1:8080' })
const { data: body, error } = await api.GET('/api/v1/system/status')
if (body) console.log(body.data.ready)
if (error) console.error(error.code)
```
