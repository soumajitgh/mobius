import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type InfiniteData,
} from "@tanstack/react-query";
import { useFocusEffect } from "expo-router";
import { useCallback, useMemo, useState } from "react";

import { useApiClient } from "@/core/providers/api-provider";
import {
  apiErrorFromResponse,
  type components,
  type SessionListParams,
} from "@/core/api";
import { useSettings } from "@/core/settings";

export type Project = components["schemas"]["Project"];
export type ProjectSession = components["schemas"]["Session"];
type ProjectList = components["schemas"]["ProjectList"];
type ProjectSessionList = components["schemas"]["SessionList"];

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
  running: () => ["projects", "running"] as const,
  detail: (id: string) => ["projects", "detail", id] as const,
  previews: () => ["projects", "preview"] as const,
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
  const sessionInterval = usePollInterval("sessions");
  const query = useInfiniteQuery({
    queryKey: projectKeys.list(),
    queryFn: ({ pageParam, signal }) =>
      api.projects.list({ cursor: pageParam, limit: PROJECT_PAGE, signal }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last: ProjectList) => last.next_cursor ?? undefined,
    refetchInterval,
    refetchIntervalInBackground: false,
  });
  const activeQuery = useQuery({
    queryKey: projectKeys.running(),
    queryFn: async ({ signal }) => {
      const { data, response, error } = await api.raw.GET("/api/v1/sessions", {
        params: { query: { filter: "active", limit: 3 } },
        signal,
      });
      if (!data) throw apiErrorFromResponse(response, error);
      return data;
    },
    refetchInterval: sessionInterval,
    refetchIntervalInBackground: false,
  });
  const projects = useMemo(
    () => flatten(query.data, (page) => page.projects),
    [query.data],
  );
  return {
    ...query,
    projects,
    running: activeQuery.data?.sessions ?? [],
  };
}

export function useSessionPreview(projectId: string) {
  const api = useApiClient();
  const refetchInterval = usePollInterval("sessions");
  return useQuery({
    queryKey: [...projectKeys.previews(), projectId],
    queryFn: ({ signal }) =>
      api.projects.listSessions(projectId, {
        limit: 3,
        sort: "recent",
        signal,
      }),
    refetchInterval,
    refetchIntervalInBackground: false,
  });
}

export function useProject(projectId: string) {
  const api = useApiClient();
  const queryClient = useQueryClient();
  const refetchInterval = usePollInterval("projects");
  return useQuery<Project>({
    enabled: !!projectId,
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
 * query, filtered and sorted server-side.
 */
export function useProjectSessions(
  projectId: string,
  {
    query = "",
    sort = "recent",
    filter,
  }: { query?: string; sort?: SessionSort; filter?: SessionFilter } = {},
) {
  const api = useApiClient();
  const refetchInterval = usePollInterval("sessions");
  const result = useInfiniteQuery({
    queryKey: [
      ...projectKeys.sessions(projectId),
      { query, sort, filter },
    ] as const,
    queryFn: async ({ pageParam, signal }) => {
      if (!projectId) {
        const { data, response, error } = await api.raw.GET(
          "/api/v1/sessions",
          {
            params: {
              query: {
                cursor: pageParam,
                limit: SESSION_PAGE,
                query: query || undefined,
                sort,
                filter,
              },
            },
            signal,
          },
        );
        if (!data) throw apiErrorFromResponse(response, error);
        return data;
      }
      return api.projects.listSessions(projectId, {
        cursor: pageParam,
        limit: SESSION_PAGE,
        query,
        sort,
        filter,
        signal,
      });
    },
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last: ProjectSessionList) =>
      last.next_cursor ?? undefined,
    // Keep results during typing, but never show stale rows under another
    // project's name, filter or date order.
    placeholderData: (data, previous) => {
      if (!previous) return undefined;
      const [, , id, params] = previous.queryKey;
      return id === projectId &&
        params.filter === filter &&
        params.sort === sort
        ? data
        : undefined;
    },
    refetchInterval,
    refetchIntervalInBackground: false,
  });
  const sessions = useMemo(
    () => flatten(result.data, (page) => page.sessions),
    [result.data],
  );
  return { ...result, sessions };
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

export type SessionAction = "star" | "unstar" | "delete";

export function useChangeSessions() {
  const { raw } = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: async ({
      action,
      targets,
    }: {
      action: SessionAction;
      targets: ProjectSession[];
    }) => {
      const path = "/api/v1/sessions/{sessionId}";
      const failed: string[] = [];
      let firstError: unknown;
      // Bound concurrent sandbox cleanups. Each request has its own deadline.
      for (let i = 0; i < targets.length; i += 3) {
        await Promise.all(
          targets.slice(i, i + 3).map(async ({ id: sessionId }) => {
            const params = { path: { sessionId } };
            try {
              const { response, error } =
                action === "delete"
                  ? await raw.DELETE(path, { params })
                  : await raw.PATCH(path, {
                      params,
                      body: { starred: action === "star" },
                    });
              if (!response.ok) throw apiErrorFromResponse(response, error);
            } catch (error) {
              firstError ??= error;
              failed.push(sessionId);
            }
          }),
        );
      }
      return { failed, firstError };
    },
    onSettled: (_result, _error, { targets }) => {
      const keys: (readonly string[])[] = [
        projectKeys.list(),
        projectKeys.running(),
        projectKeys.sessions(""),
      ];
      for (const id of new Set(targets.map((s) => s.project_id)))
        keys.push(projectKeys.detail(id), projectKeys.sessions(id), [
          ...projectKeys.previews(),
          id,
        ]);
      return Promise.all(
        keys.map((queryKey) => cache.invalidateQueries({ queryKey })),
      );
    },
  });
}
