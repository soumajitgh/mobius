import { useQueryClient } from "@tanstack/react-query";
import { useFocusEffect } from "expo-router";
import { useCallback, useEffect, useRef, useState } from "react";
import { AppState } from "react-native";

import { useApiClient } from "@/core/providers/api-provider";
import { createSessionStream, type SessionStreamState } from "@/core/api";
import { useAuth } from "@/core/auth/auth-context";
import { projectKeys } from "@/features/projects";

import {
  EMPTY_TRANSCRIPT,
  foldTranscriptEvents,
  type Session,
  type SessionEvent,
  type TranscriptState,
} from "../conversation/transcript";

import { sessionKeys } from "../queries/keys";
export function useSessionStream(sessionId: string) {
  const api = useApiClient();
  const { session: authSession } = useAuth();
  const cache = useQueryClient();

  const [transcript, setTranscript] =
    useState<TranscriptState>(EMPTY_TRANSCRIPT);
  const [streamState, setStreamState] = useState<SessionStreamState>("paused");
  const [loadingInitial, setLoadingInitial] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [retry, setRetry] = useState(0);
  const [focused, setFocused] = useState(true);
  const [appActive, setAppActive] = useState(
    AppState.currentState === "active",
  );

  const latestSeqRef = useRef(0);
  useEffect(() => {
    latestSeqRef.current = transcript.latestSeq;
  }, [transcript.latestSeq]);

  useFocusEffect(
    useCallback(() => {
      setFocused(true);
      return () => setFocused(false);
    }, []),
  );

  useEffect(() => {
    const sub = AppState.addEventListener("change", (next) => {
      setAppActive(next === "active");
    });
    return () => sub.remove();
  }, []);

  const catchUp = useCallback(
    async (afterSeq: number, signal?: AbortSignal) => {
      let cursor = afterSeq;
      let hasMore = true;
      let running = false;
      const collected: SessionEvent[] = [];
      while (hasMore) {
        const page = await api.sessions.listEvents(sessionId, {
          after: cursor,
          limit: 200,
          signal,
        });
        collected.push(...page.events);
        running = page.lifecycle === "working";
        if (page.events.length > 0) {
          cursor = Math.max(
            cursor,
            page.events[page.events.length - 1]?.sequence ?? cursor,
          );
        }
        hasMore = page.has_more && page.events.length > 0;
      }
      setTranscript((prev) => {
        const next = foldTranscriptEvents(prev, collected);
        return next.running === running ? next : { ...next, running };
      });
      return cursor;
    },
    [api, sessionId],
  );

  const canStream = Boolean(
    sessionId && authSession?.serverUrl && focused && appActive,
  );

  useEffect(() => {
    if (!canStream || !authSession?.serverUrl) {
      return;
    }

    const controller = new AbortController();
    let stream: ReturnType<typeof createSessionStream> | undefined;

    void (async () => {
      try {
        const syncedSeq = await catchUp(
          latestSeqRef.current,
          controller.signal,
        );
        if (controller.signal.aborted) return;
        setLoadError(null);
        setLoadingInitial(false);

        stream = createSessionStream(
          {
            baseUrl: authSession.serverUrl,
            sessionId,
            initialAfter: syncedSeq,
            getAccessToken: (forceRefresh) => api.getAccessToken(forceRefresh),
          },
          {
            onState: setStreamState,
            onFrame: (frame) => {
              if (frame.session) {
                cache.setQueryData<Session>(
                  sessionKeys.detail(sessionId),
                  frame.session,
                );
              }
              if (
                (frame.frame === "event" ||
                  frame.frame === "delta" ||
                  frame.frame === "transient") &&
                frame.event
              ) {
                const ev = frame.event;
                if (ev.type === "browser_changed" && ev.browser) {
                  const running = ev.browser.running;
                  cache.setQueryData<Session>(
                    sessionKeys.detail(sessionId),
                    (prev) =>
                      prev ? { ...prev, browser_running: running } : prev,
                  );
                }
                if (ev.type === "commands_updated" && ev.commands) {
                  cache.setQueryData(sessionKeys.commands(sessionId), {
                    items: ev.commands,
                  });
                }
                setTranscript((prev) => foldTranscriptEvents(prev, [ev]));
                if (ev.type === "turn_ended") {
                  void cache.invalidateQueries({
                    queryKey: sessionKeys.changes(sessionId),
                  });
                  void cache.invalidateQueries({
                    queryKey: sessionKeys.files(sessionId),
                  });
                  void cache.invalidateQueries({
                    queryKey: sessionKeys.pullRequest(sessionId),
                  });
                  void cache.invalidateQueries({ queryKey: projectKeys.all });
                }
              }
            },
            onResync: () => catchUp(latestSeqRef.current),
            onNotFound: () => {
              void cache.invalidateQueries({
                queryKey: sessionKeys.detail(sessionId),
              });
            },
          },
        );
        stream.start();
      } catch (err) {
        if (!controller.signal.aborted) {
          setLoadError(err);
          setLoadingInitial(false);
        }
      }
    })();

    return () => {
      controller.abort();
      stream?.stop();
    };
  }, [
    canStream,
    sessionId,
    authSession?.serverUrl,
    api,
    cache,
    catchUp,
    retry,
  ]);

  const reload = () => {
    setLoadError(null);
    setLoadingInitial(true);
    setRetry((value) => value + 1);
  };

  return {
    transcript,
    streamState: canStream ? streamState : "paused",
    loadingInitial,
    loadError,
    reload,
  };
}
