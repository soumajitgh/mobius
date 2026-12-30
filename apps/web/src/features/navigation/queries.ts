import type { Project, Session, SessionList } from "@mobius/api";
import {
  infiniteQueryOptions,
  queryOptions,
  useMutation,
  useQueryClient,
  type InfiniteData,
} from "@tanstack/react-query";
import { toast } from "sonner";
import { api, isApiError } from "@/lib/api-client";

const SIDEBAR_PROJECT_LIMIT = 5;
const SIDEBAR_SESSION_PAGE_SIZE = 30;
const SIDEBAR_POLL_INTERVAL_MS = 5_000;

export const navigationKeys = {
  all: ["navigation"] as const,
  projects: () => [...navigationKeys.all, "projects"] as const,
  sessions: () => [...navigationKeys.all, "sessions"] as const,
};

export interface SidebarProjectsData {
  projects: Project[];
  moreProjects: boolean;
  totalCount: number;
}

function projectSortTime(project: Project): number {
  const raw =
    project.last_activity_at ?? project.updated_at ?? project.created_at;
  const parsed = Date.parse(raw);
  return Number.isFinite(parsed) ? parsed : 0;
}

export function sidebarProjectsQueryOptions() {
  return queryOptions({
    queryKey: navigationKeys.projects(),
    queryFn: async ({ signal }): Promise<SidebarProjectsData> => {
      const result = await api.projects.list({ limit: 50, signal });
      const sorted = [...result.projects].sort((a, b) => {
        const diff = projectSortTime(b) - projectSortTime(a);
        if (diff !== 0) return diff;
        return a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
      });
      return {
        projects: sorted.slice(0, SIDEBAR_PROJECT_LIMIT),
        moreProjects:
          sorted.length > SIDEBAR_PROJECT_LIMIT || Boolean(result.next_cursor),
        totalCount: sorted.length,
      };
    },
    staleTime: 15_000,
  });
}

export function sidebarSessionsInfiniteQueryOptions() {
  return infiniteQueryOptions({
    queryKey: navigationKeys.sessions(),
    queryFn: ({ pageParam, signal }) =>
      api.sessions.list({
        sort: "recent",
        limit: SIDEBAR_SESSION_PAGE_SIZE,
        cursor: pageParam || undefined,
        signal,
      }),
    initialPageParam: "",
    getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
    staleTime: 5_000,
    refetchInterval: SIDEBAR_POLL_INTERVAL_MS,
    refetchIntervalInBackground: false,
  });
}

function updateSessionInPages(
  data: InfiniteData<SessionList> | undefined,
  sessionId: string,
  updater: (session: Session) => Session,
): InfiniteData<SessionList> | undefined {
  if (!data) return data;
  return {
    ...data,
    pages: data.pages.map((page) => ({
      ...page,
      sessions: page.sessions.map((session) =>
        session.id === sessionId ? updater(session) : session,
      ),
    })),
  };
}

function removeSessionFromPages(
  data: InfiniteData<SessionList> | undefined,
  sessionId: string,
): InfiniteData<SessionList> | undefined {
  if (!data) return data;
  return {
    ...data,
    pages: data.pages.map((page) => ({
      ...page,
      sessions: page.sessions.filter((session) => session.id !== sessionId),
    })),
  };
}

export function useToggleSessionStarMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      sessionId,
      starred,
    }: {
      sessionId: string;
      starred: boolean;
    }) => api.sessions.update(sessionId, { starred }),
    onMutate: async ({ sessionId, starred }) => {
      await qc.cancelQueries({ queryKey: navigationKeys.sessions() });
      const previous = qc.getQueryData<InfiniteData<SessionList>>(
        navigationKeys.sessions(),
      );
      qc.setQueryData<InfiniteData<SessionList>>(
        navigationKeys.sessions(),
        (old) =>
          updateSessionInPages(old, sessionId, (session) => ({
            ...session,
            starred,
          })),
      );
      return { previous };
    },
    onError: (error, _variables, context) => {
      if (context?.previous) {
        qc.setQueryData(navigationKeys.sessions(), context.previous);
      }
      toast.error(
        isApiError(error)
          ? error.message
          : "Could not update session pin state.",
      );
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: navigationKeys.sessions() });
    },
  });
}

export function useRenameSessionMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({ sessionId, title }: { sessionId: string; title: string }) =>
      api.sessions.update(sessionId, { title: title.trim() }),
    onSuccess: (updated) => {
      qc.setQueryData<InfiniteData<SessionList>>(
        navigationKeys.sessions(),
        (old) => updateSessionInPages(old, updated.id, () => updated),
      );
      toast.success("Session renamed.");
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not rename session.",
      );
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: navigationKeys.sessions() });
    },
  });
}

export function useDeleteSessionMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (sessionId: string) => api.sessions.delete(sessionId),
    onMutate: async (sessionId) => {
      await qc.cancelQueries({ queryKey: navigationKeys.sessions() });
      const previous = qc.getQueryData<InfiniteData<SessionList>>(
        navigationKeys.sessions(),
      );
      qc.setQueryData<InfiniteData<SessionList>>(
        navigationKeys.sessions(),
        (old) => removeSessionFromPages(old, sessionId),
      );
      return { previous };
    },
    onSuccess: () => {
      toast.success("Session deleted.");
    },
    onError: (error, _sessionId, context) => {
      if (context?.previous) {
        qc.setQueryData(navigationKeys.sessions(), context.previous);
      }
      toast.error(
        isApiError(error) ? error.message : "Could not delete session.",
      );
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: navigationKeys.sessions() });
      void qc.invalidateQueries({ queryKey: navigationKeys.projects() });
    },
  });
}
