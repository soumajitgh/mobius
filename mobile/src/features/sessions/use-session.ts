import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useFocusEffect } from "expo-router";
import { useCallback, useEffect, useRef, useState } from "react";
import { AppState } from "react-native";

import {
  createSessionStream,
  useApiClient,
  type AttachmentUploadFile,
  type SendMessagePayload,
  type SessionStreamState,
} from "@/core/api";
import { useAuth } from "@/core/auth/auth-context";
import { projectKeys } from "@/features/projects/use-projects";

import {
  EMPTY_TRANSCRIPT,
  foldTranscriptEvents,
  type LLMProfile,
  type Session,
  type SessionEvent,
  type TranscriptState,
} from "./transcript";

export const sessionKeys = {
  all: ["sessions"] as const,
  detail: (id: string) => ["sessions", "detail", id] as const,
  changes: (id: string) => ["sessions", "changes", id] as const,
  commands: (id: string) => ["sessions", "commands", id] as const,
  files: (id: string) => ["sessions", "files", id] as const,
  pullRequest: (id: string) => ["sessions", "pull-request", id] as const,
  metrics: (id: string) => ["sessions", "metrics", id] as const,
  llmProfiles: () => ["llm-profiles"] as const,
};

export function useSession(sessionId: string) {
  const api = useApiClient();
  return useQuery({
    queryKey: sessionKeys.detail(sessionId),
    enabled: Boolean(sessionId),
    queryFn: ({ signal }) => api.sessions.get(sessionId, { signal }),
  });
}

export function useLLMProfiles() {
  const api = useApiClient();
  return useQuery({
    queryKey: sessionKeys.llmProfiles(),
    queryFn: ({ signal }) => api.llmProfiles.list({ signal }),
    staleTime: 60_000,
  });
}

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
        running = page.running;
        if (page.events.length > 0) {
          cursor = Math.max(
            cursor,
            page.events[page.events.length - 1]?.seq ?? cursor,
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
                    commands: ev.commands,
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

export function useSendMessage(sessionId: string) {
  const api = useApiClient();
  return useMutation({
    mutationFn: (payload: SendMessagePayload) =>
      api.sessions.sendMessage(sessionId, payload),
  });
}

export function useSessionCommands(sessionId: string, enabled: boolean) {
  const api = useApiClient();
  return useQuery({
    queryKey: sessionKeys.commands(sessionId),
    enabled: Boolean(sessionId) && enabled,
    queryFn: ({ signal }) => api.sessions.listCommands(sessionId, { signal }),
    staleTime: 30_000,
  });
}

export function useSessionFiles(sessionId: string, enabled: boolean) {
  const api = useApiClient();
  return useQuery({
    queryKey: sessionKeys.files(sessionId),
    enabled: Boolean(sessionId) && enabled,
    queryFn: ({ signal }) => api.sessions.listFiles(sessionId, { signal }),
    staleTime: 15_000,
  });
}

export function useUploadAttachment(sessionId: string) {
  const api = useApiClient();
  return useMutation({
    mutationFn: (file: AttachmentUploadFile) =>
      api.sessions.uploadAttachment(sessionId, file),
  });
}

export function useCancelTurn(sessionId: string) {
  const api = useApiClient();
  return useMutation({
    mutationFn: () => api.sessions.cancel(sessionId),
  });
}

export function useReplyPermission(sessionId: string) {
  const api = useApiClient();
  return useMutation({
    mutationFn: ({ itemId, optionId }: { itemId: string; optionId: string }) =>
      api.sessions.replyPermission(sessionId, itemId, optionId),
  });
}

export function useUpdateSession(sessionId: string) {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (body: Parameters<typeof api.sessions.update>[1]) =>
      api.sessions.update(sessionId, body),
    onSuccess: (updated) => {
      cache.setQueryData(sessionKeys.detail(sessionId), updated);
      void cache.invalidateQueries({ queryKey: projectKeys.all });
    },
  });
}

export function useStartSession(sessionId: string) {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: () => api.sessions.start(sessionId),
    onSuccess: (updated) => {
      cache.setQueryData(sessionKeys.detail(sessionId), updated);
      void cache.invalidateQueries({ queryKey: projectKeys.all });
    },
  });
}

export function useDeleteSession(sessionId: string) {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: () => api.sessions.delete(sessionId),
    onSuccess: () => {
      cache.removeQueries({ queryKey: sessionKeys.detail(sessionId) });
      void cache.invalidateQueries({ queryKey: projectKeys.all });
    },
  });
}

export function useSessionChanges(
  sessionId: string,
  enabled: boolean,
  includeHunks = true,
  running = false,
) {
  const api = useApiClient();
  return useQuery({
    queryKey: [...sessionKeys.changes(sessionId), includeHunks],
    // Only refresh the lightweight summary during a turn.
    refetchInterval: running && !includeHunks ? 8000 : false,
    enabled: Boolean(sessionId) && enabled,
    queryFn: ({ signal }) =>
      api.sessions.getChanges(sessionId, { includeHunks, signal }),
    staleTime: 10_000,
  });
}

export function useSessionPullRequest(sessionId: string, enabled: boolean) {
  const api = useApiClient();
  return useQuery({
    queryKey: sessionKeys.pullRequest(sessionId),
    enabled: Boolean(sessionId) && enabled,
    queryFn: ({ signal }) => api.sessions.getPullRequest(sessionId, { signal }),
    staleTime: 10_000,
  });
}

export function useDraftPullRequest(sessionId: string) {
  const api = useApiClient();
  return useMutation({
    mutationFn: () => api.sessions.draftPullRequest(sessionId),
  });
}

export function useSubmitPullRequest(sessionId: string) {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (body: Parameters<typeof api.sessions.submitPullRequest>[1]) =>
      api.sessions.submitPullRequest(sessionId, body),
    onSuccess: () => {
      void cache.invalidateQueries({
        queryKey: sessionKeys.pullRequest(sessionId),
      });
      void cache.invalidateQueries({ queryKey: sessionKeys.detail(sessionId) });
    },
  });
}

export function useSyncPullRequest(sessionId: string) {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: () => api.sessions.syncPullRequest(sessionId),
    onSuccess: () => {
      void cache.invalidateQueries({
        queryKey: sessionKeys.pullRequest(sessionId),
      });
      void cache.invalidateQueries({ queryKey: sessionKeys.detail(sessionId) });
      void cache.invalidateQueries({ queryKey: projectKeys.all });
    },
  });
}

export function usePushBranch(sessionId: string) {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (commitMessage?: string) =>
      api.sessions.pushBranch(sessionId, commitMessage),
    onSuccess: () => {
      void cache.invalidateQueries({
        queryKey: sessionKeys.pullRequest(sessionId),
      });
    },
  });
}

export function useModelStar() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (p: LLMProfile) => api.llmProfiles.setStar(p.id, !p.starred),
    onSuccess: (_, p) => {
      cache.setQueryData<{ profiles: LLMProfile[] }>(
        sessionKeys.llmProfiles(),
        (current) =>
          current && {
            profiles: current.profiles.map((item) =>
              item.id === p.id ? { ...item, starred: !p.starred } : item,
            ),
          },
      );
    },
  });
}
