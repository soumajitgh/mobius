import { URL } from "react-native-url-polyfill";

import type { components } from "../generated";

export type SessionStreamFrame = components["schemas"]["SessionStreamFrame"];
export type SessionStreamState =
  "paused" | "connecting" | "connected" | "reconnecting";

const WS_CLOSE_UNAUTHORIZED = 4001;
const WS_CLOSE_NOT_FOUND = 4004;
const WS_CLOSE_RESYNC_REQUIRED = 4009;

export function sessionStreamURL(
  baseUrl: string,
  sessionId: string,
  after: number,
): string {
  const url = new URL(baseUrl);
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error("Expected an HTTP or HTTPS API origin.");
  }
  const scheme = url.protocol === "https:" ? "wss://" : "ws://";
  const path = `/api/v1/sessions/${encodeURIComponent(sessionId)}/stream`;
  const query = after > 0 ? `?after=${after}` : "";
  return `${scheme}${url.host}${path}${query}`;
}

function parseFrame(raw: unknown): SessionStreamFrame | undefined {
  if (typeof raw !== "string") return undefined;
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return undefined;
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    return undefined;
  }
  const frame = (parsed as { frame?: unknown }).frame;
  if (
    frame !== "snapshot" &&
    frame !== "event" &&
    frame !== "delta" &&
    frame !== "transient" &&
    frame !== "status"
  ) {
    return undefined;
  }
  return parsed as SessionStreamFrame;
}

export type SessionStreamCallbacks = {
  onState: (state: SessionStreamState) => void;
  onFrame: (frame: SessionStreamFrame) => void;
  onResync?: () => Promise<number | void> | number | void;
  onNotFound?: () => void;
};

export function createSessionStream(
  config: {
    baseUrl: string;
    sessionId: string;
    initialAfter?: number;
    getAccessToken: (forceRefresh?: boolean) => Promise<string | null>;
  },
  callbacks: SessionStreamCallbacks,
) {
  let active = false;
  let socket: WebSocket | undefined;
  let retryTimer: ReturnType<typeof setTimeout> | undefined;
  let connectTimer: ReturnType<typeof setTimeout> | undefined;
  let attempts = 0;
  let cursor = Math.max(0, config.initialAfter ?? 0);

  function clearTimers() {
    if (retryTimer) {
      clearTimeout(retryTimer);
      retryTimer = undefined;
    }
    if (connectTimer) {
      clearTimeout(connectTimer);
      connectTimer = undefined;
    }
  }

  function disconnect() {
    clearTimers();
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

  function scheduleReconnect(forceRefresh = false) {
    if (!active) return;
    callbacks.onState("reconnecting");
    const cap = Math.min(20_000, 500 * 2 ** Math.min(attempts++, 6));
    const delay = cap * (0.5 + Math.random() / 2);
    retryTimer = setTimeout(() => {
      void connect(forceRefresh);
    }, delay);
  }

  async function connect(forceRefresh = false) {
    if (!active) return;
    const token = await config.getAccessToken(forceRefresh);
    if (!active) return;
    if (!token) {
      scheduleReconnect(false);
      return;
    }

    let ws: WebSocket;
    try {
      ws = new WebSocket(
        sessionStreamURL(config.baseUrl, config.sessionId, cursor),
      );
    } catch {
      scheduleReconnect(false);
      return;
    }
    socket = ws;

    connectTimer = setTimeout(() => {
      if (!active || socket !== ws) return;
      disconnect();
      scheduleReconnect(false);
    }, 8_000);

    ws.onopen = () => {
      if (!active || socket !== ws) return;
      clearTimeout(connectTimer);
      connectTimer = undefined;
      // Log-safe first-frame authentication (never leaks JWT in URLs).
      try {
        ws.send(JSON.stringify({ type: "auth", token }));
      } catch {
        disconnect();
        scheduleReconnect(false);
      }
    };

    ws.onmessage = (event) => {
      if (!active || socket !== ws) return;
      const frame = parseFrame(event.data);
      if (!frame) return;
      if (frame.frame === "snapshot") {
        attempts = 0;
        callbacks.onState("connected");
      }
      if (
        frame.frame === "event" &&
        frame.event &&
        typeof frame.event.seq === "number" &&
        frame.event.seq > cursor
      ) {
        cursor = frame.event.seq;
      }
      callbacks.onFrame(frame);
    };

    ws.onerror = () => {
      // Close handler manages reconnects.
    };

    ws.onclose = (ev) => {
      if (!active || socket !== ws) return;
      disconnect();
      if (ev.code === WS_CLOSE_NOT_FOUND) {
        active = false;
        callbacks.onState("paused");
        callbacks.onNotFound?.();
        return;
      }
      if (ev.code === WS_CLOSE_UNAUTHORIZED) {
        scheduleReconnect(true);
        return;
      }
      if (ev.code === WS_CLOSE_RESYNC_REQUIRED && callbacks.onResync) {
        void Promise.resolve(callbacks.onResync())
          .then((nextSeq) => {
            if (typeof nextSeq === "number" && nextSeq > cursor) {
              cursor = nextSeq;
            }
            scheduleReconnect(false);
          })
          .catch(() => scheduleReconnect(false));
        return;
      }
      scheduleReconnect(false);
    };
  }

  return {
    start() {
      if (active) return;
      active = true;
      callbacks.onState("connecting");
      void connect(false);
    },
    stop() {
      active = false;
      disconnect();
      callbacks.onState("paused");
    },
    setCursor(nextSeq: number) {
      if (nextSeq > cursor) {
        cursor = nextSeq;
      }
    },
  };
}
