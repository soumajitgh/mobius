---
title: Session browser
description: Watch a session's browser live over WebSocket, as a thumbnail or at full size.
---

# Session browser

Each session's agent can use a headless Chromium browser inside the session's sandbox, through a set of browser tools that Mobius gives every harness. The browser starts the first time the agent uses one of these tools, and runs until the session's sandbox stops. You can watch it live: the server relays what the browser draws as JPEG pictures over a WebSocket.

| URL | Carries |
| --- | --- |
| `GET /api/v1/sessions/{sessionId}/browser/stream` | [`BrowserStreamFrame`](/docs/reference/schemas/browserstreamframe) JSON messages |

Use `ws://` for an `http://` server and `wss://` for an `https://` server.

## Know when the browser runs

A [session](/docs/reference/schemas/session) reports `browser_running`. Each time the browser starts or stops, the session stream sends a `transient` frame whose event has `type` `browser_changed` and carries `browser.running`. The event is not stored, so after a reconnect read `browser_running` from the snapshot.

Open the browser stream when `browser_running` is `true`, and close it when a `browser_changed` event reports `false`. Opening it while the browser does not run returns one `ended` frame with `reason` `not_running`, then closes the socket.

## Connect

```text
ws://127.0.0.1:8080/api/v1/sessions/{sessionId}/browser/stream?mode=thumbnail
```

Authenticate in one of two ways:

- **Header**: send `Authorization: Bearer $ACCESS_TOKEN` with the upgrade request.
- **First message**: without the header, send `{"type":"auth","token":"<access token>"}` within 5 seconds of connecting. React Native's WebSocket cannot set headers, so the mobile app uses this.

`mode` chooses the picture size:

| Mode | Pictures | Rate |
| --- | --- | --- |
| `thumbnail` (default) | Up to 320 × 180, JPEG quality 60 | At most two a second, the latest one each time |
| `full` | Up to 1280 × 720, the browser window's size, JPEG quality 70 | Every picture the browser draws |

The browser renders small pictures only while no viewer of the session watches in full mode. A thumbnail viewer of a session that someone watches in full mode receives the full-size pictures, still at most two a second. These sizes and rates are server defaults, not part of the contract, and may change.

Switch modes without reconnecting by sending `{"type":"mode","mode":"full"}`. Any other message after authentication, or a message over 4096 bytes, closes the stream with `1008 Policy Violation`.

## Read frames

The stream first sends the latest state and the latest picture, then each change:

```json
{"frame":"state","state":{"running":true,"active":"9A3F","tabs":[{"id":"9A3F","url":"https://example.com/","title":"Example Domain"}]}}
{"frame":"image","image":{"tab":"9A3F","width":320,"height":180,"time":"2026-12-15T10:00:00.250Z","data":"/9j/4AAQ..."}}
```

- **`state`**: the browser's open tabs. `active` names the tab the pictures show: the tab the agent most recently opened or navigated. It is absent while no tab is open. When Chromium exits on its own, the stream stays open and sends a state with `running` `false`; a later tool call starts a new browser.
- **`image`**: one base64-encoded JPEG of the active tab. `width` and `height` are the picture's size, and `time` is when the browser drew it. A page that does not change sends no new pictures, so the last picture stays current.
- **`ended`**: the last frame before the server closes the stream with `1000 Normal Closure`. `reason` is `not_running` when the browser did not run at connect, or `sandbox_stopped` when the session's sandbox stopped. Do not reconnect until `browser_running` is `true` again.

Only the newest frame waits for a slow client: when the server has not yet sent a picture, a newer one replaces it. The stream is view-only; you cannot click or type into the browser.

## Refused connections and closes

If the server refuses the upgrade, it answers with a [problem](./errors.md):

| Code | Status | What to do |
| --- | --- | --- |
| `invalid_input` | 400 | Send `thumbnail` or `full` as `mode`. |
| `invalid_credentials` | 401 | Refresh the access token and reconnect. |
| `origin_forbidden` | 403 | Browsers may open the stream only from the server's own origin, an origin listed in `MOBIUS_SERVER_CORS_ORIGINS` or loopback in development. |
| `not_found` | 404 | The session does not exist or belongs to another account. |

With first-message authentication, the server closes the socket instead:

| Close | Reason | What to do |
| --- | --- | --- |
| `4001` | The first message was not a valid `auth` message, or the token is invalid. | Refresh the access token and reconnect. |
| `4004` | The session does not exist or belongs to another account. | Stop. |
| `1001 Going Away` | The server is shutting down. | Reconnect with backoff. |
| Network error | Connection lost, or a picture took longer than 15 seconds to send. | Reconnect with backoff while `browser_running` is `true`. |

The server pings every 20 seconds.

On mobile, close the stream when the app goes to the background, and reconnect when it returns.
