import { URL } from "react-native-url-polyfill";

import type { components } from "../generated";

export type BrowserStreamFrame = components["schemas"]["BrowserStreamFrame"];
export type BrowserViewMode = components["schemas"]["BrowserViewMode"];
export type BrowserStreamState =
  "paused" | "connecting" | "connected" | "reconnecting" | "ended";

const WS_CLOSE_UNAUTHORIZED = 4001;
const WS_CLOSE_NOT_FOUND = 4004;

export function browserStreamURL(
  baseUrl: string,
  sessionId: string,
  mode: BrowserViewMode,
): string {
  const url = new URL(baseUrl);
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error("Expected an HTTP or HTTPS API origin.");
  }
  const scheme = url.protocol === "https:" ? "wss://" : "ws://";
  const path = `/api/v1/sessions/${encodeURIComponent(sessionId)}/browser/stream`;
  return `${scheme}${url.host}${path}?mode=${mode}`;
}

function parseFrame(raw: unknown): BrowserStreamFrame | undefined {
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
  if (frame !== "state" && frame !== "image" && frame !== "ended") {
    return undefined;
  }
  return parsed as BrowserStreamFrame;
}

export type BrowserStreamCallbacks = {
  onState: (state: BrowserStreamState) => void;
  onFrame: (frame: BrowserStreamFrame) => void;
};

/**
 * Streams a session's browser. It reconnects after a dropped connection and
 * stops for good once the server ends the stream: the browser stopped, and
 * the caller opens a new stream when the session reports it running again.
 */
export function createBrowserStream(
  config: {
    baseUrl: string;
    sessionId: string;
    mode: BrowserViewMode;
    getAccessToken: (forceRefresh?: boolean) => Promise<string | null>;
  },
  callbacks: BrowserStreamCallbacks,
) {
  let active = false;
  let socket: WebSocket | undefined;
  let retryTimer: ReturnType<typeof setTimeout> | undefined;
  let connectTimer: ReturnType<typeof setTimeout> | undefined;
  let attempts = 0;
  let mode = config.mode;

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

  function finish(state: BrowserStreamState) {
    active = false;
    disconnect();
    callbacks.onState(state);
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

    const initialMode = mode;
    let ws: WebSocket;
    try {
      ws = new WebSocket(
        browserStreamURL(config.baseUrl, config.sessionId, initialMode),
      );
    } catch {
      scheduleReconnect(false);
      return;
    }
    socket = ws;
    let connected = false;

    connectTimer = setTimeout(() => {
      if (!active || socket !== ws) return;
      disconnect();
      scheduleReconnect(false);
    }, 8_000);

    ws.onopen = () => {
      if (!active || socket !== ws) return;
      clearTimeout(connectTimer);
      connectTimer = undefined;
      // First-frame authentication keeps the token out of the URL.
      try {
        ws.send(JSON.stringify({ type: "auth", token }));
        if (mode !== initialMode) {
          ws.send(JSON.stringify({ type: "mode", mode }));
        }
      } catch {
        disconnect();
        scheduleReconnect(false);
      }
    };

    ws.onmessage = (event) => {
      if (!active || socket !== ws) return;
      const frame = parseFrame(event.data);
      if (!frame) return;
      if (frame.frame === "ended") {
        callbacks.onFrame(frame);
        finish("ended");
        return;
      }
      if (!connected) {
        connected = true;
        attempts = 0;
        callbacks.onState("connected");
      }
      callbacks.onFrame(frame);
    };

    ws.onerror = () => {
      // The close handler reconnects.
    };

    ws.onclose = (ev) => {
      if (!active || socket !== ws) return;
      disconnect();
      if (ev.code === WS_CLOSE_NOT_FOUND) {
        finish("ended");
        return;
      }
      scheduleReconnect(ev.code === WS_CLOSE_UNAUTHORIZED);
    };
  }

  return {
    start() {
      if (active) return;
      active = true;
      attempts = 0;
      callbacks.onState("connecting");
      void connect(false);
    },
    stop() {
      if (!active) return;
      finish("paused");
    },
    setMode(next: BrowserViewMode) {
      if (next === mode) return;
      mode = next;
      const ws = socket;
      if (!ws || ws.readyState !== WebSocket.OPEN) return;
      try {
        ws.send(JSON.stringify({ type: "mode", mode: next }));
      } catch {
        // A reconnect asks for the new mode in its URL.
      }
    },
  };
}
