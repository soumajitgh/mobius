import type { Project, SessionListQuery } from "@mobius/api";
import { queryOptions } from "@tanstack/react-query";
import { api } from "@/lib/api-client";

export type DashboardStatusFilter =
  "" | "running" | "starting" | "idle" | "failed";

const DASHBOARD_POLL_INTERVAL_MS = 15_000;
const DASHBOARD_PROJECT_LIMIT = 3;

export const dashboardKeys = {
  all: ["dashboard"] as const,
  sessions: (status: DashboardStatusFilter) =>
    [...dashboardKeys.all, "sessions", status] as const,
  projects: () => [...dashboardKeys.all, "projects"] as const,
};

export function dashboardSessionsQueryOptions(status: DashboardStatusFilter) {
  const filter: SessionListQuery["filter"] = status || undefined;
  return queryOptions({
    queryKey: dashboardKeys.sessions(status),
    queryFn: ({ signal }) =>
      api.sessions.list({
        sort: "recent",
        filter,
        limit: 100,
        signal,
      }),
    staleTime: 5_000,
    refetchInterval: DASHBOARD_POLL_INTERVAL_MS,
    refetchIntervalInBackground: false,
  });
}

function projectActivityTime(project: Project): number {
  if (!project.last_activity_at) return 0;
  const parsed = Date.parse(project.last_activity_at);
  return Number.isFinite(parsed) ? parsed : 0;
}

export function dashboardProjectsQueryOptions() {
  return queryOptions({
    queryKey: dashboardKeys.projects(),
    queryFn: async ({ signal }): Promise<Project[]> => {
      const result = await api.projects.list({ limit: 50, signal });
      const active = result.projects
        .filter((p) => p.session_count > 0)
        .sort((a, b) => projectActivityTime(b) - projectActivityTime(a));
      const unused = result.projects
        .filter((p) => p.session_count === 0)
        .sort((a, b) =>
          a.name.localeCompare(b.name, undefined, { sensitivity: "base" }),
        );
      return [...active, ...unused].slice(0, DASHBOARD_PROJECT_LIMIT);
    },
    staleTime: 10_000,
    refetchInterval: DASHBOARD_POLL_INTERVAL_MS,
    refetchIntervalInBackground: false,
  });
}
