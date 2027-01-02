---
title: Errors
description: Problem Details error format, HTTP status codes and the machine-readable error codes the Mobius API returns.
---

# Errors

Errors use [RFC 9457 Problem Details](https://www.rfc-editor.org/rfc/rfc9457) with the `application/problem+json` media type. Read the problem object directly at the top level. Only successful JSON responses use the `data` wrapper. Every problem has a stable, machine-readable `code`. Branch on `code`, not on `title`, which is for people and may change.

```json
{
  "type": "about:blank",
  "title": "Conflict",
  "status": 409,
  "code": "stream_reset"
}
```

| Field | Description |
| --- | --- |
| `type` | Always `about:blank` today. |
| `title` | Short human-readable summary, usually the HTTP reason phrase. |
| `status` | The HTTP status code, repeated for convenience. |
| `code` | Machine-readable error code, listed below. |
| `fields` | Present on validation errors: a map from field name to what is wrong with it. |

Validation errors name the fields that failed:

```json
{
  "type": "about:blank",
  "title": "Invalid input",
  "status": 400,
  "code": "invalid_input",
  "fields": { "email": "invalid" }
}
```

## Status codes

| Status | Meaning |
| --- | --- |
| `200 OK`, `201 Created`, `202 Accepted` | Success with a body, a created resource or an accepted background task or turn. |
| `204 No Content` | Success with nothing to return. |
| `304 Not Modified` | The monitoring snapshot matches your `If-None-Match`. |
| `400 Bad Request` | Malformed request, invalid input field, query parameter or cursor. |
| `401 Unauthorized` | Missing, expired or revoked access token. Refresh and retry once. |
| `403 Forbidden` | Not allowed, such as plain HTTP in production or a cross-origin request. |
| `404 Not Found` | The resource does not exist or does not belong to you. |
| `405 Method Not Allowed` | The endpoint exists, but does not support this HTTP method. See the `Allow` header. |
| `409 Conflict` | The resource is in a state that does not allow the request. |
| `413 Content Too Large` | The request body or uploaded attachment is too large. |
| `415 Unsupported Media Type` | The uploaded attachment is not a supported image format. |
| `422 Unprocessable Content` | Well-formed, but rejected by an upstream provider or unsupported by the active harness. |
| `426 Upgrade Required` | Connect to the stream with a WebSocket client. |
| `429 Too Many Requests` | Rate limited. See [Rate limits](./rate-limits.md). |
| `500 Internal Server Error` | Unexpected server error. Report it with the `X-Request-ID`. |
| `501 Not Implemented` | The HTTP transport cannot upgrade to a WebSocket. |
| `502 Bad Gateway` | An upstream LLM or Git provider failed. |
| `503 Service Unavailable` | The server is starting, shutting down, or a dependency is unavailable. Retry later. |
| `504 Gateway Timeout` | The handler reached its deadline without sending a response. |

## Error codes

### Common

| Code | Status | Meaning |
| --- | --- | --- |
| `invalid_input` | 400, 426 | Check the request body, parameters or WebSocket handshake. See `fields` when present. |
| `invalid_credentials` | 401 | The access token, refresh token or credentials are not valid. |
| `forbidden` | 403 | The account may not perform this operation. |
| `https_required` | 403 | The server runs in production and the request did not arrive over HTTPS. |
| `not_found` | 404 | The resource does not exist or is not yours. |
| `method_not_allowed` | 405 | The path does not accept this HTTP method; check the `Allow` header. |
| `onboarding_required` | 409 | The installation has no account yet. Create the account with `POST /api/v1/auth/setup` first. |
| `already_initialized` | 409 | Onboarding has already completed for this installation. |
| `body_too_large` | 413 | The JSON request body exceeds the limit, which is 16 KiB for most operations. |
| `rate_limited` | 429 | Too many requests. Wait and retry. |
| `not_ready`, `unavailable` | 503 | The server is initializing, shutting down or cannot reach its storage or session service. |
| `request_timeout` | 504 | Check whether a write took effect before retrying. |
| `internal_error` | 500 | Unexpected server error. |

### System events and streams

| Code | Status | Meaning |
| --- | --- | --- |
| `invalid_cursor` | 400 | `stream_id` or `after` is malformed. The system stream also requires both `stream_id` and `after`, or neither. Project, session and task lists also return it for a `cursor` that is not a `next_cursor` from an earlier page. |
| `stream_reset` | 409 | The server restarted and the `stream_id` changed. Start again without a cursor. |
| `stream_unavailable` | 501, 503 | The stream cannot accept another subscriber right now. |
| `origin_forbidden` | 403 | A browser sent a CORS preflight or WebSocket upgrade from an origin not allowed by same-origin rules, `MOBIUS_SERVER_CORS_ORIGINS` or loopback origins in development. |

### Provider connections

| Code | Status | Meaning |
| --- | --- | --- |
| `local_server_only` | 403 | Start ChatGPT sign-in directly on the server using loopback. |
| `auth_session_busy` | 409 | Wait for an authentication attempt to finish before starting another. |
| `auth_code_not_expected` | 409 | Check the session state before sending another code. |
| `git_token_type_unsupported` | 422 | Use a supported access token type. |
| `git_missing_scopes` | 422 | Grant the required scopes and try again. |
| `provider_signout_failed`, `provider_revoke_failed` | 502 | The subscription could not be signed out or revoked. Check its status before retrying. |
| `provider_key_rejected` | 422 | The provider rejected the API key. |
| `provider_unavailable` | 502 | The provider could not be reached to validate the key, list models or check a model during profile creation. |
| `provider_connection_conflict` | 409 | The Git account already exists on this host, a replacement token belongs to another account, or the project Git selection changed during a write. |
| `provider_connection_in_use` | 409 | An LLM profile, project or session still uses the connection. Review these references before removing it. |
| `provider_connection_active` | 409 | Sign out of the provider before removing the connection. |
| `provider_connection_managed` | 409 | Server environment variables manage the connection, so it cannot be changed through the API. |

Unknown providers and mismatched connection IDs return `404 not_found`. Missing credentials or fields for the wrong authentication method return `400 invalid_input`. See [Providers](./providers.md).

### Monitoring

| Code | Status | Meaning |
| --- | --- | --- |
| `metrics_unavailable` | 503 | Metrics collection is not available on this host. |

Invalid `range`, `from`, `to` or `max_points` query parameters return `400 invalid_input` with `fields` naming the invalid parameter.

### Projects and Git

| Code | Status | Meaning |
| --- | --- | --- |
| `git_connection_required` | 409 | Choose a matching `git_connection_id` or send `null` for anonymous access. |
| `git_provider_not_connected` | 409 | The account has no usable token for the provider. Connect it on the dashboard's Git providers page. |
| `git_token_rejected` | 422 | The provider rejected the submitted token. Check it before retrying. |
| `git_connection_rejected` | 409 | The provider rejected the saved token. Rotate the credential. |
| `git_provider_unavailable` | 502 | The Git provider could not be reached or failed. Retry later. |

### Sessions

| Code | Status | Meaning |
| --- | --- | --- |
| `profile_required` | 409 | Choose a compatible model before starting a session or sending another message. |
| `harness_update_in_progress` | 409 | Wait for the current harness update to finish. |
| `harness_no_previous_version` | 409 | No earlier version is available to restore. |
| `idempotency_conflict` | 409 | Reuse the original request or start a new operation with a fresh key. |
| `task_queue_full` | 409 | The account already has 100 queued follow-ups. Cancel one or wait for a task to start. |
| `session_busy` | 409 | Another turn, start or profile switch is already running in this session. |
| `permission_already_resolved` | 409 | The permission request has already been answered. |
| `session_not_ready` | 503 | The session sandbox or harness is not ready yet. |
| `message_too_large` | 413 | The message text exceeds 16 KiB. |
| `attachment_too_large` | 413 | The uploaded image exceeds 8 MiB. |
| `unsupported_media_type` | 415 | The uploaded file is not a valid PNG, JPEG, WebP or GIF image. |
| `unsupported_capability` | 422 | The request attaches images, but the session's active harness does not advertise image input. |

Project validation errors use `invalid_input`, with `fields` naming `name`, `description`, `repository_url`, `git_connection_id`, `default_branch`, `setup_instructions` or `sandbox_image`: `required`, `max` (too long) or `invalid`. A `sandbox_image` the server does not offer is `invalid`. An invalid `limit`, `query`, `sort` or `filter` on a project, session or repository list is `invalid_input` with `fields` naming the parameter.

New codes may appear within API version 1. Handle unknown codes by their HTTP status.

## Retrying

Before retrying a write, check whether it took effect or reuse the original [idempotency key](./index.md#collections-and-writes) while it remains valid. For network failures, timeouts, `429` and `5xx` responses, use exponential backoff and jitter. Honor `Retry-After` when it is present. Do not retry other `4xx` responses without changing the request; for `401`, refresh the access token once as described in [Authentication](./authentication.md#refresh-tokens).
