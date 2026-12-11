---
title: Real-time streams
description: Follow system and session events over WebSocket, and resume after a disconnect without gaps.
---

# Real-time streams

Mobius pushes events over two WebSockets. Both start by replaying what you missed after your cursor, then send live events. Neither accepts messages from the client; it only reads.

| Stream | URL | Authentication | Carries |
| --- | --- | --- | --- |
| System stream | `GET /api/v1/system/stream` | None | [`SystemEvent`](/docs/reference/schemas/systemevent) JSON messages |
| Session stream | `GET /api/v1/projects/{projectId}/sessions/{sessionId}/stream` | Bearer token | [`SessionFrame`](/docs/reference/schemas/sessionframe) JSON messages |

Use `ws://` for an `http://` server and `wss://` for an `https://` server.

## System stream

```text
ws://127.0.0.1:8080/api/v1/system/stream
ws://127.0.0.1:8080/api/v1/system/stream?stream_id=f6048800-520f-4a52-9be8-108910784f58&after=42
```

Each message is one system event, in the same envelope as [system event replay](./pagination.md#system-events). Without a cursor, the stream sends every retained event and then live ones. With `stream_id` and `after`, it sends the events after that sequence. Send both, or neither.

If the upgrade is refused, the server answers with a [problem](./errors.md) instead of switching protocols:

| Code | Status | What to do |
| --- | --- | --- |
| `invalid_cursor` | 400 | Fix the query. |
| `stream_reset` | 409 | The server restarted. Reconnect without a cursor and reset derived state. |
| `stream_unavailable` | 503 | Retry with backoff. |
| `origin_forbidden` | 403 | Browsers may open the stream only from the server's own origin. Native clients send no `Origin` header and are not affected. |

Native WebSocket APIs, including React Native's, do not expose the HTTP status of a refused upgrade. The mobile app calls [`GET /api/v1/system/events`](/docs/reference/get-system-events) with the same cursor when a connection fails, which returns the problem as JSON, and then decides whether to reset.

## Session stream

Open the stream with the access token in the `Authorization` header of the upgrade request, and the last `seq` you hold:

```ts
const url = `wss://mobius.example.com/api/v1/projects/${projectId}/sessions/${sessionId}/stream?after=${lastSeq}`
// React Native accepts headers as the third argument; browsers do not.
const socket = new WebSocket(url, undefined, { headers: { Authorization: `Bearer ${accessToken}` } })
```

Every message is a `SessionFrame` with a `type`:

| `type` | Fields | Meaning |
| --- | --- | --- |
| `sync` | `after`, `running` | Always first. The cursor the stream resumes after, and whether a turn is running. |
| `event` | `event` | A stored [`SessionEvent`](/docs/reference/schemas/sessionevent) with a `seq`. Save its `seq` as your cursor. |
| `transient` | `event` | State that is not stored, such as a tool call's progress. It has no `seq`; a later event with the same `item_id` replaces it. |
| `delta` | `item_id`, `kind`, `text` | Text to append to the `message` or `thought` that `item_id` names, until an event with that `item_id` replaces it. |

```json
{ "type": "sync", "after": 41, "running": true }
{ "type": "event", "event": { "seq": 42, "type": "turn_started", "time": "2026-12-11T09:00:00Z" } }
{ "type": "delta", "item_id": "msg_1", "kind": "message", "text": "Looking at the failing test" }
{ "type": "event", "event": { "seq": 43, "type": "agent_message", "item_id": "msg_1", "time": "2026-12-11T09:00:04Z", "text": "Looking at the failing test now." } }
```

Ignore frame types and event types you do not know.

## Reconnecting

Connections drop: phones sleep, networks change and servers restart. Keep the last cursor you **applied**, not the last one received, and reconnect with it.

| Close | Reason | What to do |
| --- | --- | --- |
| `1001 Going Away` | The server is restarting, or the system journal moved on. | Reconnect with your cursor after a short delay. |
| `1013 Try Again Later` | The client fell too far behind the session's live events. | Reconnect with your last `seq`. |
| `1008 Policy Violation` | The client sent a message. | Do not send messages on these sockets. |
| Network error | Connection lost. | Reconnect with exponential backoff and jitter. |

The server pings every 20 seconds. Most WebSocket clients answer pings automatically.

On mobile, close streams when the app goes to the background and reconnect with the saved cursor when it returns, instead of keeping sockets open. Use [push notifications](./sessions.md#push-notifications) to hear about sessions while the app is closed.
