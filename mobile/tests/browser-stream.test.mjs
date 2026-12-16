import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import test from "node:test";

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier === "react-native-url-polyfill") {
      return {
        shortCircuit: true,
        url: "data:text/javascript,export const URL = globalThis.URL;",
      };
    }
    return nextResolve(specifier, context);
  },
});

const { createBrowserStream } =
  await import("../src/core/api/streams/browser-stream.ts");

class FakeWebSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSED = 3;
  static instances = [];

  constructor(url) {
    this.url = url;
    this.readyState = FakeWebSocket.CONNECTING;
    this.sent = [];
    this.onopen = null;
    this.onmessage = null;
    this.onerror = null;
    this.onclose = null;
    FakeWebSocket.instances.push(this);
  }

  send(data) {
    this.sent.push(JSON.parse(data));
  }

  close() {
    this.readyState = FakeWebSocket.CLOSED;
  }

  open() {
    this.readyState = FakeWebSocket.OPEN;
    this.onopen?.();
  }

  receive(frame) {
    this.onmessage?.({ data: JSON.stringify(frame) });
  }
}

test("setMode while connecting is reconciled after auth on open", async () => {
  const prevWS = globalThis.WebSocket;
  FakeWebSocket.instances = [];
  globalThis.WebSocket = FakeWebSocket;
  try {
    const states = [];
    const frames = [];
    const stream = createBrowserStream(
      {
        baseUrl: "http://127.0.0.1:8080",
        sessionId: "abc123def456",
        mode: "thumbnail",
        getAccessToken: async () => "tok-1",
      },
      {
        onState: (s) => states.push(s),
        onFrame: (f) => frames.push(f),
      },
    );

    stream.start();
    // Wait for getAccessToken microtask to construct the WebSocket.
    await Promise.resolve();
    assert.equal(FakeWebSocket.instances.length, 1);
    const ws = FakeWebSocket.instances[0];
    assert.match(ws.url, /\?mode=thumbnail$/);

    // Switch to full while the handshake is still CONNECTING.
    stream.setMode("full");
    assert.equal(ws.sent.length, 0);

    // Once open, auth is sent first, followed immediately by the reconciled mode.
    ws.open();
    assert.deepEqual(ws.sent, [
      { type: "auth", token: "tok-1" },
      { type: "mode", mode: "full" },
    ]);

    // Receiving an image frame marks the stream connected even before a state frame.
    ws.receive({
      frame: "image",
      image: {
        tab: "t1",
        width: 1280,
        height: 720,
        time: "2026-12-15T10:00:00Z",
        data: "AAA",
      },
    });
    assert.equal(states.at(-1), "connected");
    assert.equal(frames.length, 1);

    stream.stop();
  } finally {
    globalThis.WebSocket = prevWS;
  }
});
