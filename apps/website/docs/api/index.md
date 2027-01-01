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
| [Providers](/docs/reference/providers) | Git and LLM provider discovery, connections and subscription sign-in |
| [LLM Profiles](/docs/reference/llm-profiles) | Discovered models, saved presets and starred models |
| [Harnesses](/docs/reference/harnesses) | Installed harness versions, manual updates, rollbacks and auto-update settings |
| [Monitoring](/docs/reference/monitoring) | Host, server and sandbox resource usage |
| [Projects](/docs/reference/projects) | Projects and sandbox images, with session counts and last activity |
| [Sessions](/docs/reference/sessions) | Session lifecycle, transcripts, slash commands, workspace files, image attachments, pull requests and web editor launch |
| [Tasks](/docs/reference/tasks) | Queued follow-up tasks across sessions |
| [Git](/docs/reference/git) | Repository sources and search for choosing a project's repository |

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
