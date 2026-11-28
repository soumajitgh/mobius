# ADR 0003 · Use REST and WebSocket

Use the existing OpenAPI document for status and replay queries and keep `/healthz` compatible. Use WebSocket for server-to-client event delivery, with a separately validated JSON Schema envelope. Epoch and sequence identify replay positions. Bounded subscriber queues protect publishers from slow clients.

The system stream is process-local. Future session streams require durable, authorized replay and persistence before broadcast. Execution lifetime belongs to the server and should be independent of these transport connections.
