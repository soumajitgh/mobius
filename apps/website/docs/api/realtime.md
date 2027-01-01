---
title: Real-time stream
description: Follow system events over WebSocket and resume after a disconnect without gaps.
---

# Real-time stream

Mobius pushes system events, such as `system.started`, over a WebSocket. The stream first replays what you missed after your cursor, then sends live events. It does not accept messages from the client.

| URL | Authentication | Carries |
| --- | --- | --- |
| `GET /api/v1/system/stream` | None | [`SystemEvent`](/docs/reference/schemas/systemevent) JSON messages |

Use `ws://` for an `http://` server and `wss://` for an `https://` server.

## Connect

```text
ws://127.0.0.1:8080/api/v1/system/stream
ws://127.0.0.1:8080/api/v1/system/stream?stream_id=f6048800-520f-4a52-9be8-108910784f58&after=42
```

Each message is one system event, in the same envelope as [system event replay](./pagination.md#system-events). Without a cursor, the stream sends every retained event and then the live ones. With `stream_id` and `after`, it sends the events after that sequence. Send both, or neither.

```ts
const socket = new WebSocket(`ws://127.0.0.1:8080/api/v1/system/stream?stream_id=${streamId}&after=${lastSequence}`)
socket.onmessage = (message) => {
  const event = JSON.parse(message.data)
  apply(event)
  lastSequence = event.sequence
}
```

Skip event types and versions you do not know.

## Refused connections

If the server refuses the upgrade, it answers with a [problem](./errors.md) instead of switching protocols:

| Code | Status | What to do |
| --- | --- | --- |
| `invalid_cursor` | 400 | Fix the query. |
| `stream_reset` | 409 | The server restarted. Reconnect without a cursor and reset derived state. |
| `stream_unavailable` | 503 | Retry with backoff. |
| `origin_forbidden` | 403 | Browsers may open the stream only from the server's own origin, an origin listed in `MOBIUS_SERVER_CORS_ORIGINS` or loopback in development. Native clients send no `Origin` header and are not affected. |

Native WebSocket APIs, including React Native's, do not expose the HTTP status of a refused upgrade. When a connection fails, the mobile app calls [`GET /api/v1/system/events`](/docs/reference/get-system-events) with the same cursor and `limit=1`. That request returns the problem as JSON, so the app can tell whether to reset.

## Reconnecting

Connections drop: phones sleep, networks change and servers restart. Keep the sequence of the last event you **applied**, not the last one you received, and reconnect with it.

| Close | Reason | What to do |
| --- | --- | --- |
| `1001 Going Away` | The journal moved on, or the server is shutting down. | Reconnect with your cursor after a short delay. |
| `1008 Policy Violation` | The client sent a message. | Do not send messages on this socket. |
| Network error | Connection lost. | Reconnect with exponential backoff and jitter. |

The server pings every 20 seconds. Most WebSocket clients answer pings automatically.

On mobile, close the stream when the app goes to the background, and reconnect with the saved cursor when it returns, instead of keeping the socket open.
