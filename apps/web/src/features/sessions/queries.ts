import type {
  Session,
  SessionMetrics,
  SubmitPullRequestInput,
} from "@mobius/api";
import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import { toast } from "sonner";
import { dashboardKeys } from "@/features/dashboard";
import { navigationKeys } from "@/features/navigation";
import { api, isApiError } from "@/lib/api-client";

export const sessionsKeys = {
  all: ["sessions"] as const,
  detail: (sessionId: string) =>
    [...sessionsKeys.all, "detail", sessionId] as const,
  events: (sessionId: string) =>
    [...sessionsKeys.all, "events", sessionId] as const,
  metrics: (sessionId: string) =>
    [...sessionsKeys.all, "metrics", sessionId] as const,
  pr: (sessionId: string) => [...sessionsKeys.all, "pr", sessionId] as const,
  llmProfiles: () => [...sessionsKeys.all, "llm-profiles"] as const,
};

export function sessionDetailQueryOptions(sessionId: string) {
  return queryOptions({
    queryKey: sessionsKeys.detail(sessionId),
    queryFn: ({ signal }) => api.sessions.get(sessionId, { signal }),
    staleTime: 2_000,
    refetchInterval: (query) => {
      const data = query.state.data as Session | undefined;
      if (data?.lifecycle === "starting") return 1_500;
      return 15_000;
    },
    refetchIntervalInBackground: false,
  });
}

export function sessionEventsQueryOptions(
  sessionId: string,
  enabled: boolean = true,
) {
  return queryOptions({
    queryKey: sessionsKeys.events(sessionId),
    queryFn: ({ signal }) =>
      api.sessions.listEvents(sessionId, { limit: 500, signal }),
    enabled,
    staleTime: 5_000,
  });
}

export function sessionMetricsQueryOptions(
  sessionId: string,
  enabled: boolean = true,
) {
  return queryOptions({
    queryKey: sessionsKeys.metrics(sessionId),
    queryFn: ({ signal }) => api.sessions.getMetrics(sessionId, { signal }),
    enabled,
    staleTime: 2_000,
    refetchInterval: (query) => {
      const data = query.state.data as SessionMetrics | undefined;
      if (data?.poll_ms && data.poll_ms > 0) {
        return Math.max(2_000, data.poll_ms);
      }
      return 5_000;
    },
    refetchIntervalInBackground: false,
    retry: false,
  });
}

export function sessionPRQueryOptions(
  sessionId: string,
  enabled: boolean = true,
) {
  return queryOptions({
    queryKey: sessionsKeys.pr(sessionId),
    queryFn: ({ signal }) => api.sessions.getPullRequest(sessionId, { signal }),
    enabled,
    staleTime: 0,
  });
}

export function llmProfilesQueryOptions(enabled: boolean = true) {
  return queryOptions({
    queryKey: sessionsKeys.llmProfiles(),
    queryFn: ({ signal }) => api.profiles.list({ signal }),
    enabled,
    staleTime: 30_000,
  });
}

export function useStartSessionMutation(sessionId: string) {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: () => api.sessions.startRuntime(sessionId),
    onSuccess: (updated) => {
      qc.setQueryData(sessionsKeys.detail(sessionId), updated);
      void qc.invalidateQueries({ queryKey: navigationKeys.sessions() });
      void qc.invalidateQueries({ queryKey: dashboardKeys.all });
      toast.success("Session starting…");
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not start session.",
      );
    },
  });
}

export function useSwitchSessionProfileMutation(sessionId: string) {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (profileId: string) =>
      api.sessions.update(sessionId, { profile_id: profileId }),
    onSuccess: (updated) => {
      qc.setQueryData(sessionsKeys.detail(sessionId), updated);
      toast.success("Model switched.");
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not switch model.",
      );
    },
  });
}

export function useReplyPermissionMutation(sessionId: string) {
  return useMutation({
    mutationFn: ({ itemId, optionId }: { itemId: string; optionId: string }) =>
      api.sessions.replyPermission(sessionId, itemId, optionId),
    onError: (error) => {
      toast.error(
        isApiError(error)
          ? error.message
          : "Could not submit permission response.",
      );
    },
  });
}

export function useOpenEditorMutation(sessionId: string) {
  return useMutation({
    mutationFn: () => api.sessions.openEditor(sessionId),
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not launch web editor.",
      );
    },
  });
}

export function useDraftPRMutation(sessionId: string) {
  return useMutation({
    mutationFn: () => api.sessions.draftPullRequest(sessionId),
    onError: (error) => {
      toast.error(
        isApiError(error)
          ? error.message
          : "Could not generate pull request draft.",
      );
    },
  });
}

export function useSubmitPRMutation(sessionId: string) {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (body: SubmitPullRequestInput) =>
      api.sessions.submitPullRequest(sessionId, body),
    onSuccess: () => {
      toast.success("Pull request submitted.");
      void qc.invalidateQueries({ queryKey: sessionsKeys.detail(sessionId) });
      void qc.invalidateQueries({ queryKey: sessionsKeys.pr(sessionId) });
      void qc.invalidateQueries({ queryKey: navigationKeys.sessions() });
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not submit pull request.",
      );
    },
  });
}

export function useSyncPRMutation(sessionId: string) {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: () => api.sessions.syncPullRequest(sessionId),
    onSuccess: () => {
      toast.success("Pull request status refreshed.");
      void qc.invalidateQueries({ queryKey: sessionsKeys.detail(sessionId) });
      void qc.invalidateQueries({ queryKey: sessionsKeys.pr(sessionId) });
      void qc.invalidateQueries({ queryKey: navigationKeys.sessions() });
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not refresh pull request.",
      );
    },
  });
}

export function usePushBranchMutation(sessionId: string) {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (commitMessage?: string) =>
      api.sessions.pushBranch(
        sessionId,
        commitMessage ? { commit_message: commitMessage } : {},
      ),
    onSuccess: () => {
      toast.success("Branch push started.");
      void qc.invalidateQueries({ queryKey: sessionsKeys.pr(sessionId) });
    },
    onError: (error) => {
      toast.error(isApiError(error) ? error.message : "Could not push branch.");
    },
  });
}
