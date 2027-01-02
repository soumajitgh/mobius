import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { useApiClient } from "@/core/providers/api-provider";
import { type AttachmentUploadFile, type SendMessagePayload } from "@/core/api";
import { projectKeys } from "@/features/projects";

import { sessionKeys } from "../queries/keys";
export { sessionKeys } from "../queries/keys";
export { useSessionStream } from "./use-session-stream";
export function useSession(sessionId: string) {
  const api = useApiClient();
  return useQuery({
    queryKey: sessionKeys.detail(sessionId),
    enabled: Boolean(sessionId),
    queryFn: ({ signal }) => api.sessions.get(sessionId, { signal }),
  });
}

export function useSendMessage(sessionId: string) {
  const api = useApiClient();
  return useMutation({
    mutationFn: (payload: SendMessagePayload) =>
      api.sessions.createTurn(sessionId, payload),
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
    mutationFn: (turnId: string) => api.sessions.cancelTurn(sessionId, turnId),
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
    mutationFn: () => api.sessions.startRuntime(sessionId),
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
      api.sessions.getChanges(sessionId, {
        include_hunks: includeHunks,
        signal,
      }),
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
      api.sessions.pushBranch(
        sessionId,
        commitMessage ? { commit_message: commitMessage } : {},
      ),
    onSuccess: () => {
      void cache.invalidateQueries({
        queryKey: sessionKeys.pullRequest(sessionId),
      });
    },
  });
}
