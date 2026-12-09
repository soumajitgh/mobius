# System event transport

The system stream is a local development demo. Each process generates a new UUID epoch and publishes one real `system.started` event when startup completes. Each event has a unique ID, an epoch in `stream_id`, a strictly increasing positive safe-integer sequence, a type, a schema version, a UTC RFC 3339 timestamp and a payload. [Event schema](https://github.com/soumajitgh/mobius/blob/main/api/events/event.schema.json) · [Startup example](https://github.com/soumajitgh/mobius/blob/main/api/events/examples/system-started.json)

## REST replay

```text
GET /api/v1/system/events?after=0&limit=100
GET /api/v1/system/events?stream_id=<epoch>&after=<last-processed-sequence>&limit=100
```

Replay returns `stream_id`, `oldest_sequence`, `latest_sequence`, `events` in ascending order and `has_more`. Omit `after` to start at the oldest retained event. `after=0` asks for the stream from its beginning. An empty journal has zero for both bounds, an empty array and `has_more: false`. A cursor equal to the latest sequence also yields an empty array. The limit defaults to 100 and accepts 1–256.

Use the last event you applied as the next exclusive cursor and keep the epoch with it. HTTP 400 with `invalid_cursor` means a malformed query. HTTP 409 with `stream_reset` means the epoch changed, retention passed the cursor or the cursor exceeds the latest sequence. On 409, discard the old cursor, refresh process status and replay without either cursor argument.

## WebSocket

```text
ws://127.0.0.1:8080/api/v1/system/stream
ws://127.0.0.1:8080/api/v1/system/stream?stream_id=<epoch>&after=<last-processed-sequence>
```

An initial connection takes neither argument. A reconnect supplies both. The server captures retained history and subscribes to live events atomically, writes history first and sends one JSON text message per event. An empty replay waits for live messages. A bad cursor gets HTTP 400, a reset gets 409 and a full or stopping stream gets 503. Standard upgrade checks can return 4xx, including 403 for a disallowed Origin. Browser origins must match the server and native WebSocket clients can omit Origin for trusted local development.

The server pings every 20 seconds and bounds writes and pings to 3 seconds. Application frames from clients trigger a policy close. Up to 32 connections can subscribe, each with a live queue of 16 events. Queue overflow or server shutdown closes the stream with code 1001 when the peer can receive the close frame. The journal retains up to `EVENT_RETENTION` entries, 256 by default.

Clients validate frames before applying them, deduplicate by epoch and sequence, and reconnect using the last applied cursor. Clients may advance past well-formed unknown types or schema versions. A change that breaks an existing payload increments its version. A disconnected client can recover only within retention and the current process epoch. This transport has replayable delivery within those limits. Future session streams need durable storage and authorization before fan-out.

The Expo client uses capped backoff with jitter, probes REST replay to detect 409 when native WebSockets hide the handshake response, and pauses the transport when backgrounded. REST status loads independently.
