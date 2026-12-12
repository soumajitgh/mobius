import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
  type InfiniteData,
} from "@tanstack/react-query";
import { useFocusEffect } from "expo-router";
import { useCallback, useMemo, useState } from "react";

import {
  useApiClient,
  type components,
  type SessionListParams,
} from "@/core/api";
import { useSettings } from "@/core/settings";

export type Project = components["schemas"]["Project"];
export type ProjectSession = components["schemas"]["ProjectSession"];
type ProjectList = components["schemas"]["ProjectList"];
type ProjectSessionList = components["schemas"]["ProjectSessionList"];

const PROJECT_PAGE = 25;
const SESSION_PAGE = 30;

// Sessions change state while agents work, so they refresh more often than
// the project list. Data Saver stretches both.
const POLL_MS = {
  projects: { normal: 30_000, saver: 120_000 },
  sessions: { normal: 10_000, saver: 60_000 },
} as const;

export const projectKeys = {
  all: ["projects"] as const,
  list: () => ["projects", "list"] as const,
  detail: (id: string) => ["projects", "detail", id] as const,
  sessions: (id: string) => ["projects", "sessions", id] as const,
};

/** Tracks whether the current screen is focused, to pause polling. */
function useScreenFocused(): boolean {
  const [focused, setFocused] = useState(true);
  useFocusEffect(
    useCallback(() => {
      setFocused(true);
      return () => setFocused(false);
    }, []),
  );
  return focused;
}

/**
 * Flattens cursor pages and drops repeats: an item that changes between page
 * loads can move ahead of the cursor and appear on two pages.
 */
function flatten<P, T extends { id: string }>(
  data: InfiniteData<P> | undefined,
  items: (page: P) => T[],
): T[] {
  if (!data) return [];
  const seen = new Set<string>();
  const out: T[] = [];
  for (const page of data.pages) {
    for (const item of items(page)) {
      if (seen.has(item.id)) continue;
      seen.add(item.id);
      out.push(item);
    }
  }
  return out;
}

function usePollInterval(kind: keyof typeof POLL_MS): number | false {
  const focused = useScreenFocused();
  const { isDataSaverActive } = useSettings();
  if (!focused) return false;
  return isDataSaverActive ? POLL_MS[kind].saver : POLL_MS[kind].normal;
}

export function useProjects() {
  const api = useApiClient();
  const refetchInterval = usePollInterval("projects");
  const query = useInfiniteQuery({
    queryKey: projectKeys.list(),
    queryFn: ({ pageParam, signal }) =>
      api.projects.list({ cursor: pageParam, limit: PROJECT_PAGE, signal }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last: ProjectList) => last.next_cursor ?? undefined,
    refetchInterval,
    refetchIntervalInBackground: false,
  });
  const projects = useMemo(
    () => flatten(query.data, (page) => page.projects),
    [query.data],
  );
  return { ...query, projects };
}

export function useProject(projectId: string) {
  const api = useApiClient();
  const queryClient = useQueryClient();
  const refetchInterval = usePollInterval("projects");
  return useQuery<Project>({
    queryKey: projectKeys.detail(projectId),
    queryFn: ({ signal }) => api.projects.get(projectId, { signal }),
    // Show the row the list already loaded while the project refreshes.
    placeholderData: () => {
      const list = queryClient.getQueryData<InfiniteData<ProjectList>>(
        projectKeys.list(),
      );
      return list?.pages
        .flatMap((page) => page.projects)
        .find((p) => p.id === projectId);
    },
    refetchInterval,
    refetchIntervalInBackground: false,
  });
}

export type SessionSort = NonNullable<SessionListParams["sort"]>;
export type SessionFilter = NonNullable<SessionListParams["filter"]>;

/**
 * The project's sessions, one cursor page at a time, narrowed by a search
 * query and sorted server-side. The previous results stay on screen while a
 * new query or sort loads.
 */
export function useProjectSessions(
  projectId: string,
  { query = "", sort = "recent" }: { query?: string; sort?: SessionSort } = {},
) {
  const api = useApiClient();
  const refetchInterval = usePollInterval("sessions");
  const result = useInfiniteQuery({
    queryKey: [...projectKeys.sessions(projectId), { query, sort }],
    queryFn: ({ pageParam, signal }) =>
      api.projects.listSessions(projectId, {
        cursor: pageParam,
        limit: SESSION_PAGE,
        query,
        sort,
        signal,
      }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last: ProjectSessionList) =>
      last.next_cursor ?? undefined,
    placeholderData: keepPreviousData,
    refetchInterval,
    refetchIntervalInBackground: false,
  });
  const sessions = useMemo(
    () => flatten(result.data, (page) => page.sessions),
    [result.data],
  );
  return { ...result, sessions };
}

const HIGHLIGHT_LIMIT = 3;

/**
 * Up to three sessions each that are working now, have an open or draft
 * pull request, or stopped most recently, for quick access at the top of a
 * project. A session already shown as active is left out of the pull
 * request group.
 */
export function useSessionHighlights(projectId: string) {
  const api = useApiClient();
  const refetchInterval = usePollInterval("sessions");
  const results = useQueries({
    queries: (["active", "pull_request", "stopped"] as const).map((filter) => ({
      queryKey: [...projectKeys.sessions(projectId), "highlight", filter],
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        api.projects.listSessions(projectId, {
          filter,
          limit: HIGHLIGHT_LIMIT,
          signal,
        }),
      refetchInterval,
      refetchIntervalInBackground: false,
    })),
  });
  const [active, pullRequests, stopped] = results.map(
    (r) => r.data?.sessions ?? [],
  );
  const activeIds = new Set(active.map((s) => s.id));
  return {
    active,
    pullRequests: pullRequests.filter((s) => !activeIds.has(s.id)),
    stopped,
    isPending: results.some((r) => r.isPending),
    refetch: () => Promise.all(results.map((r) => r.refetch())),
  };
}

/**
 * Stars or unstars a project. The star flips at once in every cached copy
 * and rolls back if the server refuses.
 */
export function useStarProject(projectId: string) {
  const api = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (starred: boolean) =>
      api.projects.update(projectId, { starred }),
    onMutate: async (starred) => {
      await queryClient.cancelQueries({
        queryKey: projectKeys.detail(projectId),
      });
      const detail = queryClient.getQueryData<Project>(
        projectKeys.detail(projectId),
      );
      const list = queryClient.getQueryData<InfiniteData<ProjectList>>(
        projectKeys.list(),
      );
      if (detail) {
        queryClient.setQueryData<Project>(projectKeys.detail(projectId), {
          ...detail,
          starred,
        });
      }
      if (list) {
        queryClient.setQueryData<InfiniteData<ProjectList>>(
          projectKeys.list(),
          {
            ...list,
            pages: list.pages.map((page) => ({
              ...page,
              projects: page.projects.map((p) =>
                p.id === projectId ? { ...p, starred } : p,
              ),
            })),
          },
        );
      }
      return { detail, list };
    },
    onError: (_error, _starred, context) => {
      if (context?.detail) {
        queryClient.setQueryData(projectKeys.detail(projectId), context.detail);
      }
      if (context?.list) {
        queryClient.setQueryData(projectKeys.list(), context.list);
      }
    },
    onSuccess: (project) => {
      queryClient.setQueryData(projectKeys.detail(projectId), project);
    },
    // Starred projects move to the top of the list, so reload its order.
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: projectKeys.list() }),
  });
}
