---
title: Cursors and replay
description: How the Mobius API pages through events with sequence cursors instead of offsets.
---

# Cursors and replay

Mobius events are append-only logs. Instead of page numbers, clients keep the sequence number of the last event they applied and ask for what came after it. The same cursor works for the REST replay endpoint and for reconnecting the system WebSocket, so a client never misses or repeats an event.

## System events

The system journal keeps recent server events, such as `system.started`. Each event has a `sequence` that increases by one, and the journal as a whole has a `stream_id` that changes every time the server process restarts.

Read from the oldest retained event:

```bash
curl 'http://127.0.0.1:8080/api/v1/system/events?limit=100'
```

```json
{
  "data": {
    "stream_id": "f6048800-520f-4a52-9be8-108910784f58",
    "oldest_sequence": 1,
    "latest_sequence": 1,
    "has_more": false,
    "events": [
      {
        "id": "5fbd9172-bf5f-4fc5-a424-ac74a2993ea3",
        "stream_id": "f6048800-520f-4a52-9be8-108910784f58",
        "sequence": 1,
        "type": "system.started",
        "version": 1,
        "timestamp": "2026-11-28T08:00:00Z",
        "payload": { "version": "dev" }
      }
    ]
  }
}
```

Then pass the `stream_id` and the last `sequence` you applied:

```bash
curl 'http://127.0.0.1:8080/api/v1/system/events?stream_id=f6048800-520f-4a52-9be8-108910784f58&after=1'
```

- `after` is exclusive: the response starts at `after + 1`.
- Always send `after` with the `stream_id` it came from. A malformed cursor answers `400 invalid_cursor`.
- `limit` is 1 to 256 and defaults to 100. While `has_more` is `true`, request again with the last sequence of the page.
- If the server restarted, the `stream_id` you hold is gone and the request answers `409 stream_reset`. Drop your cursor and state derived from the old stream, and read again without a cursor.
- Events past `oldest_sequence` are no longer retained. Read again without a cursor if your cursor is older than that.

The [OpenAPI document](https://github.com/soumajitgh/mobius/blob/main/packages/api/openapi.yaml) defines the SystemEvent envelope and SystemStartedEvent payload. Skip event types and versions you do not know.
