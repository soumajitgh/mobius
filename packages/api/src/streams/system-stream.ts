import type { SystemEvent } from "../types.js";
import { toWebSocketOrigin } from "./url.js";

export type SystemStreamCursor = {
  streamID: string;
  sequence: number;
};

export type SystemStreamState =
  "paused" | "connecting" | "connected" | "reconnecting";

const STREAM_PATH = "/api/v1/system/stream";
const EVENTS_PATH = "/api/v1/system/events";
const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const UTC_TIMESTAMP_RE = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/;

export function systemStreamURL(
  baseUrl: string,
  cursor?: SystemStreamCursor,
): string {
  const origin = toWebSocketOrigin(baseUrl);
  const query = cursor
    ? `?stream_id=${encodeURIComponent(cursor.streamID)}&after=${cursor.sequence}`
    : "";
  return `${origin}${STREAM_PATH}${query}`;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function decodeSystemEvent(data: unknown): SystemEvent | undefined {
  if (typeof data !== "string" || data.length > 4096) return undefined;
  let parsed: unknown;
  try {
    parsed = JSON.parse(data);
  } catch {
    return undefined;
  }
  if (
    !isRecord(parsed) ||
    typeof parsed.id !== "string" ||
    !UUID_RE.test(parsed.id) ||
    typeof parsed.stream_id !== "string" ||
    !UUID_RE.test(parsed.stream_id) ||
    typeof parsed.sequence !== "number" ||
    !Number.isSafeInteger(parsed.sequence) ||
    parsed.sequence < 1 ||
    typeof parsed.type !== "string" ||
    parsed.type.length === 0 ||
    typeof parsed.version !== "number" ||
    !Number.isSafeInteger(parsed.version) ||
    parsed.version < 1 ||
    typeof parsed.timestamp !== "string" ||
    !UTC_TIMESTAMP_RE.test(parsed.timestamp) ||
    !Number.isFinite(Date.parse(parsed.timestamp)) ||
    !isRecord(parsed.payload)
  ) {
    return undefined;
  }
  if (
    parsed.type === "system.started" &&
    parsed.version === 1 &&
    (typeof parsed.payload.version !== "string" ||
      parsed.payload.version.length < 1 ||
      parsed.payload.version.length > 128)
  ) {
    return undefined;
  }
  return {
    id: parsed.id,
    stream_id: parsed.stream_id,
    sequence: parsed.sequence,
    type: parsed.type,
    version: parsed.version,
    timestamp: parsed.timestamp,
    payload: parsed.payload,
  };
}

export async function cursorNeedsReset(
  baseUrl: string,
  cursor: SystemStreamCursor,
  signal?: AbortSignal,
): Promise<boolean> {
  const normalizedBase = baseUrl.replace(/\/+$/, "");
  const query = `?stream_id=${encodeURIComponent(cursor.streamID)}&after=${cursor.sequence}&limit=1`;
  const response = await fetch(`${normalizedBase}${EVENTS_PATH}${query}`, {
    method: "GET",
    headers: { Accept: "application/json" },
    signal,
  });
  if (response.status === 409) return true;
  if (!response.ok) {
    throw new Error(`Event replay returned HTTP ${response.status}.`);
  }
  return false;
}

export function createSystemStream(
  baseUrl: string,
  callbacks: {
    state: (state: SystemStreamState) => void;
    event: (event: SystemEvent | undefined) => void;
    reset: () => void;
  },
) {
  let activity: AbortController | undefined;
  let socket: WebSocket | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let connectDeadline: ReturnType<typeof setTimeout> | undefined;
  let cursor: SystemStreamCursor | undefined;
  let attempts = 0;

  function disconnect() {
    clearTimeout(connectDeadline);
    const ws = socket;
    socket = undefined;
    if (ws) {
      ws.onopen = ws.onclose = ws.onerror = ws.onmessage = null;
      try {
        ws.close();
      } catch {
        // Ignore close errors on already-closed sockets.
      }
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
      ws = new WebSocket(systemStreamURL(baseUrl, cursor));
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
    connectDeadline = setTimeout(failed, 5_000);
    ws.onopen = () => {
      if (signal.aborted || socket !== ws) return;
      clearTimeout(connectDeadline);
      callbacks.state("connected");
    };
    ws.onclose = ws.onerror = failed;
    ws.onmessage = (message) => {
      if (signal.aborted || socket !== ws) return;
      const received = decodeSystemEvent(message.data);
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
