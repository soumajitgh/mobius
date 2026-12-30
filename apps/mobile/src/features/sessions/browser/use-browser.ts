import { useEffect, useRef, useState } from "react";
import { AppState } from "react-native";

import { useApiClient } from "@/core/providers/api-provider";
import {
  createBrowserStream,
  type BrowserStreamState,
  type BrowserViewMode,
} from "@/core/api";
import { useAuth } from "@/core/auth/auth-context";

import {
  EMPTY_BROWSER,
  applyBrowserFrame,
  type BrowserViewState,
} from "./browser-state";

/**
 * Streams a session's browser while enabled and the app is in the
 * foreground. Switching mode keeps the connection.
 */
export function useBrowserView(
  sessionId: string,
  { enabled, mode }: { enabled: boolean; mode: BrowserViewMode },
) {
  const api = useApiClient();
  const { session: authSession } = useAuth();
  const [view, setView] = useState<BrowserViewState>(EMPTY_BROWSER);
  const [streamState, setStreamState] = useState<BrowserStreamState>("paused");
  const [appActive, setAppActive] = useState(
    AppState.currentState === "active",
  );
  const streamRef = useRef<ReturnType<typeof createBrowserStream>>(undefined);
  const modeRef = useRef(mode);
  // Before the stream effect, so a new stream opens in the current mode.
  useEffect(() => {
    modeRef.current = mode;
    streamRef.current?.setMode(mode);
  }, [mode]);

  useEffect(() => {
    const sub = AppState.addEventListener("change", (next) => {
      setAppActive(next === "active");
    });
    return () => sub.remove();
  }, []);

  const baseUrl = authSession?.serverUrl;
  const live = Boolean(enabled && appActive && baseUrl && sessionId);
  useEffect(() => {
    if (!live || !baseUrl) return;
    const stream = createBrowserStream(
      {
        baseUrl,
        sessionId,
        mode: modeRef.current,
        getAccessToken: (force) => api.getAccessToken(force),
      },
      {
        onState: setStreamState,
        onFrame: (frame) => setView((prev) => applyBrowserFrame(prev, frame)),
      },
    );
    streamRef.current = stream;
    stream.start();
    return () => {
      streamRef.current = undefined;
      stream.stop();
      setView(EMPTY_BROWSER);
    };
  }, [live, baseUrl, sessionId, api]);

  return {
    view: live ? view : EMPTY_BROWSER,
    streamState: live ? streamState : "paused",
  };
}
