---
title: Errors
description: Problem Details error format, HTTP status codes and the machine-readable error codes the Mobius API returns.
---

# Errors

Errors use [RFC 9457 Problem Details](https://www.rfc-editor.org/rfc/rfc9457) with the `application/problem+json` media type. Every problem has a stable, machine-readable `code`. Branch on `code`, not on `title`, which is for people and may change.

```json
{
  "type": "about:blank",
  "title": "Conflict",
  "status": 409,
  "code": "session_busy"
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
| `200 OK`, `201 Created` | Success with a body, or a created resource. |
| `202 Accepted` | Work started in the background. Follow the session's events for the result. |
| `204 No Content` | Success with nothing to return. |
| `304 Not Modified` | The monitoring snapshot matches your `If-None-Match`. |
| `400 Bad Request` | Malformed request, invalid query parameter or cursor. |
| `401 Unauthorized` | Missing, expired or revoked access token. Refresh and retry once. |
| `403 Forbidden` | Not allowed, such as plain HTTP in production or a cross-origin request. |
| `404 Not Found` | The resource does not exist or does not belong to you. |
| `409 Conflict` | The resource is in a state that does not allow the request. |
| `413 Content Too Large` | The request body is too large. |
| `422 Unprocessable Content` | Well-formed, but the values are not acceptable. |
| `429 Too Many Requests` | Rate limited. See [Rate limits](./rate-limits.md). |
| `500 Internal Server Error` | Unexpected server error. Report it with the `X-Request-ID`. |
| `502 Bad Gateway` | An upstream LLM provider failed. |
| `503 Service Unavailable` | The server is starting, shutting down, or a dependency is unavailable. Retry later. |

## Error codes

### Common

| Code | Status | Meaning |
| --- | --- | --- |
| `invalid_input` | 400 | A field failed validation; see `fields`. |
| `invalid_request` | 422 | The request body is not acceptable. |
| `invalid_credentials` | 401 | The access token, refresh token or credentials are not valid. |
| `forbidden` | 403 | The account may not perform this operation. |
| `https_required` | 403 | The server runs in production and the request did not arrive over HTTPS. |
| `onboarding_required` | 409 | The installation has no account yet. Complete onboarding first. |
| `not_found` | 404 | The resource does not exist or is not yours. |
| `rate_limited` | 429 | Too many requests. Wait and retry. |
| `not_ready`, `unavailable` | 503 | The server is initializing or shutting down. |
| `internal_error` | 500 | Unexpected server error. |

### System events and streams

| Code | Status | Meaning |
| --- | --- | --- |
| `invalid_cursor` | 400 | `stream_id`, `after` or `limit` is malformed. The system stream also requires both `stream_id` and `after`, or neither. |
| `stream_reset` | 409 | The server restarted and the `stream_id` changed. Start again without a cursor. |
| `stream_unavailable` | 503 | The stream cannot accept another subscriber right now. |
| `origin_forbidden` | 403 | A browser opened the system stream from another origin. |

### Sessions

| Code | Status | Meaning |
| --- | --- | --- |
| `session_busy` | 409 | A turn is running. Wait for `turn_ended` or cancel the turn. |
| `session_not_ready` | 409 | The session has not finished starting. |
| `invalid_profile` | 422 | The harness cannot run the requested LLM profile. |
| `invalid_approval` | 422 | Unknown approval policy. |
| `permission_not_pending` | 409 | The permission request was already answered, the turn ended, or the option is not offered. |
| `message_too_large` | 413 | The message is longer than the server accepts. |
| `invalid_push_device` | 422 | The push token or platform is not valid. |

### Agent credentials

| Code | Status | Meaning |
| --- | --- | --- |
| `unsupported_provider` | 400 | The provider is not one of the supported providers. |
| `invalid_provider_connection` | 400 | The connection ID is not valid. |
| `provider_key_rejected` | 422 | The provider rejected the API key. |
| `provider_unavailable` | 502 | The provider could not be reached to validate the key. |
| `provider_connection_conflict` | 409 | The connection changed while it was being saved. Read it again and retry. |
| `provider_connection_in_use` | 409 | An LLM profile uses the connection. Remove the profile first. |
| `provider_connection_active` | 409 | Sign out of the provider before removing the connection. |
| `provider_connection_managed` | 409 | Server environment variables manage the connection, so it cannot be changed through the API. |

### Monitoring

| Code | Status | Meaning |
| --- | --- | --- |
| `invalid_range` | 400 | `range` is not one of the supported windows. |
| `invalid_max_points` | 400 | `max_points` is outside 16 to 500. |
| `metrics_unavailable` | 503 | Metrics collection is not available on this host. |

New codes may appear within API version 1. Handle unknown codes by their HTTP status.

## Retrying

Retry network failures, timeouts, `429` and `5xx` responses with exponential backoff and jitter. Honor `Retry-After` when it is present. Do not retry other `4xx` responses without changing the request; for `401`, refresh the access token once as described in [Authentication](./authentication.md#refresh-tokens).
