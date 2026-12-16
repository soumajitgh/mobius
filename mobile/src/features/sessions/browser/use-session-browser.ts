import { useEffect, useMemo, useState } from "react";
import { Keyboard } from "react-native";

import { lastBrowserAction } from "../browser/browser-state";
import { type SessionView } from "../components/session-header";
import { useBrowserView } from "../browser/use-browser";

import type { TranscriptState } from "../conversation/transcript";
export function useSessionBrowser(
  sessionId: string,
  browserRunning: boolean,
  screen: SessionView,
  searchOpen: boolean,
  transcript: TranscriptState,
) {
  const [browserDismissed, setBrowserDismissed] = useState(false);
  const [browserOpen, setBrowserOpen] = useState(false);
  const [keyboardOpen, setKeyboardOpen] = useState(false);
  const [browserWasRunning, setBrowserWasRunning] = useState(browserRunning);
  if (browserWasRunning !== browserRunning) {
    setBrowserWasRunning(browserRunning);
    if (!browserRunning) {
      setBrowserDismissed(false);
      setBrowserOpen(false);
    }
  }
  useEffect(() => {
    const shown = Keyboard.addListener("keyboardDidShow", () =>
      setKeyboardOpen(true),
    );
    const hidden = Keyboard.addListener("keyboardDidHide", () =>
      setKeyboardOpen(false),
    );
    return () => {
      shown.remove();
      hidden.remove();
    };
  }, []);
  const browserDocked =
    browserRunning &&
    !browserDismissed &&
    screen === "chat" &&
    !searchOpen &&
    !keyboardOpen;
  const browser = useBrowserView(sessionId, {
    enabled: browserRunning && (browserDocked || browserOpen),
    mode: browserOpen ? "full" : "thumbnail",
  });
  const browserAction = useMemo(
    () => (browserRunning ? lastBrowserAction(transcript.items) : undefined),
    [browserRunning, transcript.items],
  );

  return {
    browserDocked,
    browserOpen,
    browser,
    keyboardOpen,
    browserAction,
    setBrowserOpen,
    setBrowserDismissed,
  };
}
