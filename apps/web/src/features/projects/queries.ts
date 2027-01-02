import type { SessionListQuery } from "@mobius/api";
import {
  infiniteQueryOptions,
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import { toast } from "sonner";
import { dashboardKeys } from "@/features/dashboard";
import { navigationKeys } from "@/features/navigation";
import { api, isApiError } from "@/lib/api-client";

export type ProjectsSort = NonNullable<SessionListQuery["sort"]>;

export const projectsKeys = {
  all: ["projects-browser"] as const,
  projects: () => [...projectsKeys.all, "projects"] as const,
  sessions: (params: {
    query: string;
    projectId: string;
    sort: ProjectsSort;
  }) => [...projectsKeys.all, "sessions", params] as const,
};

export function allProjectsQueryOptions() {
  return queryOptions({
    queryKey: projectsKeys.projects(),
    queryFn: async ({ signal }) => {
      const result = await api.projects.list({ limit: 100, signal });
      return [...result.items].sort((a, b) =>
        a.name.localeCompare(b.name, undefined, { sensitivity: "base" }),
      );
    },
    staleTime: 10_000,
  });
}

export function browserSessionsInfiniteQueryOptions(params: {
  query: string;
  projectId: string;
  sort: ProjectsSort;
}) {
  return infiniteQueryOptions({
    queryKey: projectsKeys.sessions(params),
    queryFn: ({ pageParam, signal }) =>
      api.sessions.list({
        project_id: params.projectId || undefined,
        query: params.query || undefined,
        sort: params.sort,
        limit: 30,
        cursor: pageParam || undefined,
        signal,
      }),
    initialPageParam: "",
    getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
    staleTime: 5_000,
    refetchInterval: 10_000,
    refetchIntervalInBackground: false,
  });
}

export function useDeleteProjectMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (projectId: string) => api.projects.delete(projectId),
    onSuccess: () => {
      toast.success("Project deleted.");
      void qc.invalidateQueries({ queryKey: projectsKeys.all });
      void qc.invalidateQueries({ queryKey: navigationKeys.all });
      void qc.invalidateQueries({ queryKey: dashboardKeys.all });
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not delete project.",
      );
    },
  });
}

export function useBulkSessionsMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: async ({
      action,
      sessionIds,
    }: {
      action: "start" | "star" | "unstar" | "delete";
      sessionIds: string[];
    }) => {
      const results = await Promise.allSettled(
        sessionIds.map((id) => {
          switch (action) {
            case "start":
              return api.sessions.startRuntime(id);
            case "star":
              return api.sessions.update(id, { starred: true });
            case "unstar":
              return api.sessions.update(id, { starred: false });
            case "delete":
              return api.sessions.delete(id);
          }
        }),
      );
      const failures = results.filter((r) => r.status === "rejected").length;
      return {
        total: sessionIds.length,
        succeeded: sessionIds.length - failures,
        failures,
        action,
      };
    },
    onSuccess: ({ succeeded, failures, action }) => {
      const verb =
        action === "start"
          ? "Started"
          : action === "star"
            ? "Pinned"
            : action === "unstar"
              ? "Unpinned"
              : "Deleted";
      if (failures === 0) {
        toast.success(
          `${verb} ${succeeded} ${succeeded === 1 ? "session" : "sessions"}.`,
        );
      } else {
        toast.error(
          `${verb} ${succeeded} of ${succeeded + failures} sessions (${failures} failed).`,
        );
      }
      void qc.invalidateQueries({ queryKey: projectsKeys.all });
      void qc.invalidateQueries({ queryKey: navigationKeys.all });
      void qc.invalidateQueries({ queryKey: dashboardKeys.all });
    },
  });
}
