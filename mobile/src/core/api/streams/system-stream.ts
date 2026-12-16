import { URL } from "react-native-url-polyfill";

import { cursorNeedsReset } from "../client";
import type { components } from "../generated";

type SystemEvent = components["schemas"]["SystemEvent"];
type Cursor = { streamID: string; sequence: number };
export type StreamState =
  "paused" | "connecting" | "connected" | "reconnecting";

const streamPath = "/api/v1/system/stream";
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const utcTimestamp = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/;

export function streamURL(baseUrl: string, cursor?: Cursor): string {
  const url = new URL(baseUrl);
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error("Expected an HTTP or HTTPS API origin.");
  }
  const query = cursor
    ? `?stream_id=${encodeURIComponent(cursor.streamID)}&after=${cursor.sequence}`
    : "";
  return (
    (url.protocol === "https:" ? "wss://" : "ws://") +
    url.host +
    streamPath +
    query
  );
}

function object(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function decodeEvent(data: unknown): SystemEvent | undefined {
  if (typeof data !== "string" || data.length > 4096) return;
  let e: unknown;
  try {
    e = JSON.parse(data);
  } catch {
    return;
  }
  if (
    !object(e) ||
    typeof e.id !== "string" ||
    !uuid.test(e.id) ||
    typeof e.stream_id !== "string" ||
    !uuid.test(e.stream_id) ||
    typeof e.sequence !== "number" ||
    !Number.isSafeInteger(e.sequence) ||
    e.sequence < 1 ||
    typeof e.type !== "string" ||
    e.type.length === 0 ||
    typeof e.version !== "number" ||
    !Number.isSafeInteger(e.version) ||
    e.version < 1 ||
    typeof e.timestamp !== "string" ||
    !utcTimestamp.test(e.timestamp) ||
    !Number.isFinite(Date.parse(e.timestamp)) ||
    !object(e.payload)
  )
    return;
  if (
    e.type === "system.started" &&
    e.version === 1 &&
    (typeof e.payload.version !== "string" ||
      e.payload.version.length < 1 ||
      e.payload.version.length > 128)
  )
    return;
  return {
    id: e.id,
    stream_id: e.stream_id,
    sequence: e.sequence,
    type: e.type,
    version: e.version,
    timestamp: e.timestamp,
    payload: e.payload,
  };
}

export function createSystemStream(
  baseUrl: string,
  callbacks: {
    state: (state: StreamState) => void;
    event: (event: SystemEvent | undefined) => void;
    reset: () => void;
  },
) {
  let activity: AbortController | undefined;
  let socket: WebSocket | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let connectDeadline: ReturnType<typeof setTimeout> | undefined;
  let cursor: Cursor | undefined;
  let attempts = 0;

  function disconnect() {
    clearTimeout(connectDeadline);
    const ws = socket;
    socket = undefined;
    if (ws) {
      ws.onopen = ws.onclose = ws.onerror = ws.onmessage = null;
      ws.close();
    }
  }

  function retry(signal: AbortSignal) {
    if (signal.aborted) return;
    callbacks.state("reconnecting");
    const cap = Math.min(30_000, 500 * 2 ** Math.min(attempts++, 6));
    timer = setTimeout(
      () => void reconcile(signal),
      cap * (0.5 + Math.random() / 2),
    );
  }

  async function reconcile(signal: AbortSignal) {
    try {
      // Native WebSockets do not expose the rejected upgrade's HTTP status.
      if (cursor && (await cursorNeedsReset(baseUrl, cursor, signal))) {
        if (signal.aborted) return;
        cursor = undefined;
        callbacks.event(undefined);
        callbacks.reset();
      }
      if (!signal.aborted) connect(signal);
    } catch {
      retry(signal);
    }
  }

  function connect(signal: AbortSignal) {
    let ws: WebSocket;
    try {
      ws = new WebSocket(streamURL(baseUrl, cursor));
    } catch {
      retry(signal);
      return;
    }
    socket = ws;
    const failed = () => {
      if (signal.aborted || socket !== ws) return;
      disconnect();
      retry(signal);
    };
    connectDeadline = setTimeout(failed, 5000);
    ws.onopen = () => {
      if (signal.aborted || socket !== ws) return;
      clearTimeout(connectDeadline);
      callbacks.state("connected");
    };
    ws.onclose = ws.onerror = failed;
    ws.onmessage = (message) => {
      if (signal.aborted || socket !== ws) return;
      const received = decodeEvent(message.data);
      if (
        !received ||
        (cursor &&
          (received.stream_id !== cursor.streamID ||
            received.sequence > cursor.sequence + 1))
      ) {
        failed();
        return;
      }
      if (cursor && received.sequence <= cursor.sequence) return;
      cursor = { streamID: received.stream_id, sequence: received.sequence };
      attempts = 0;
      if (received.type === "system.started" && received.version === 1) {
        callbacks.event(received);
      }
    };
  }

  return {
    resume() {
      if (activity) return;
      activity = new AbortController();
      attempts = 0;
      callbacks.state("connecting");
      void reconcile(activity.signal);
    },
    pause() {
      activity?.abort();
      activity = undefined;
      clearTimeout(timer);
      disconnect();
    },
  };
}
