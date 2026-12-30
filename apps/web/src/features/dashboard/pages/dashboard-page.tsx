import { useEffect, useState } from "react";
import type { SessionLifecycle } from "@mobius/api";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { Folder } from "lucide-react";
import { useAuthStore } from "@/features/auth";
import { PairDevicePanel } from "@/features/devices";
import { AdminPage } from "@/features/navigation";
import { formatRelativeTime } from "@/lib/format";
import {
  dashboardProjectsQueryOptions,
  dashboardSessionsQueryOptions,
  type DashboardStatusFilter,
} from "../queries";

const PAGE_SIZE = 5;

const STATUS_FILTERS: { key: DashboardStatusFilter; label: string }[] = [
  { key: "", label: "All" },
  { key: "running", label: "Running" },
  { key: "starting", label: "Starting" },
  { key: "idle", label: "Stopped" },
  { key: "failed", label: "Failed" },
];

function computeClock(firstName: string) {
  const now = new Date();
  const hour = now.getHours();
  const salutation =
    hour < 12 ? "Good morning" : hour < 18 ? "Good afternoon" : "Good evening";
  return {
    greeting: firstName ? `${salutation}, ${firstName}` : salutation,
    date: now.toLocaleDateString(undefined, {
      weekday: "long",
      month: "long",
      day: "numeric",
    }),
  };
}

function shortLifecycleLabel(lifecycle: SessionLifecycle): string {
  switch (lifecycle) {
    case "working":
      return "Working";
    case "live":
      return "Running";
    case "starting":
      return "Starting";
    case "idle":
      return "Stopped";
    case "failed":
    default:
      return "Failed";
  }
}

function lifecycleDotClass(lifecycle: SessionLifecycle): string {
  switch (lifecycle) {
    case "working":
    case "live":
      return "bg-status-ready";
    case "starting":
      return "bg-status-building";
    case "failed":
      return "bg-destructive";
    case "idle":
    default:
      return "bg-muted-foreground";
  }
}

function formatSessionCount(count: number): string {
  return count === 1 ? "1 session" : `${count} sessions`;
}

interface DashboardPageProps {
  status: DashboardStatusFilter;
  page: number;
}

export function DashboardPage({ status, page }: DashboardPageProps) {
  const account = useAuthStore((state) => state.account);
  const firstName = account?.name?.trim().split(/\s+/)[0] ?? "";

  const [clock, setClock] = useState(() => computeClock(firstName));

  useEffect(() => {
    const update = () => setClock(computeClock(firstName));
    update();
    const timer = window.setInterval(update, 60_000);
    return () => window.clearInterval(timer);
  }, [firstName]);

  const sessionsQuery = useQuery(dashboardSessionsQueryOptions(status));
  const projectsQuery = useQuery(dashboardProjectsQueryOptions());

  const sessionData = sessionsQuery.data;
  const counts = sessionData?.counts ?? {
    all: sessionData?.sessions.length ?? 0,
    running: 0,
    starting: 0,
    idle: 0,
    failed: 0,
  };
  const hasSessions = counts.all > 0;
  const allRows = sessionData?.sessions ?? [];
  const totalMatching = sessionData?.total ?? allRows.length;
  const safePage = Math.max(1, page);
  const startIdx = (safePage - 1) * PAGE_SIZE;
  const visibleRows = allRows.slice(startIdx, startIdx + PAGE_SIZE);
  const hasMore =
    startIdx + PAGE_SIZE < allRows.length ||
    (startIdx + PAGE_SIZE < totalMatching && Boolean(sessionData?.next_cursor));

  const projects = projectsQuery.data ?? [];

  function countForFilter(key: DashboardStatusFilter): number {
    switch (key) {
      case "running":
        return counts.running;
      case "starting":
        return counts.starting;
      case "idle":
        return counts.idle;
      case "failed":
        return counts.failed;
      default:
        return counts.all;
    }
  }

  return (
    <AdminPage title="Dashboard" width="default">
      <div className="@container min-w-0 text-sm">
        <div className="grid min-w-0 grid-cols-1 gap-5 @[50rem]:grid-cols-[minmax(0,1fr)_20rem] @[50rem]:items-start @[68rem]:grid-cols-[minmax(0,1fr)_23rem] @[68rem]:gap-6">
          <div className="col-span-full flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-2xl leading-tight font-semibold tracking-[-0.04em] break-words @[36rem]:text-[1.75rem]">
              {clock.greeting}
            </h2>
            <span className="text-xs text-muted-foreground">{clock.date}</span>
          </div>

          <div className="grid min-w-0 gap-5 @[68rem]:gap-6">
            {/* Recent Sessions Panel */}
            <section
              aria-labelledby="dash-sessions-heading"
              className="@container min-w-0 rounded-2xl border border-border bg-card p-5 @[68rem]:p-6"
            >
              <header className="flex flex-wrap items-center justify-between gap-2">
                <h3
                  id="dash-sessions-heading"
                  className="text-base font-semibold tracking-tight"
                >
                  Recent sessions
                </h3>
                {hasSessions ? (
                  <Link
                    to="/projects"
                    className="text-xs text-muted-foreground transition-colors hover:text-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                  >
                    View all →
                  </Link>
                ) : null}
              </header>

              {hasSessions ? (
                <nav
                  aria-label="Filter sessions by sandbox status"
                  className="mt-1 flex flex-wrap gap-x-4 border-b border-border"
                >
                  {STATUS_FILTERS.map((f) => {
                    const active = status === f.key;
                    return (
                      <Link
                        key={f.key || "all"}
                        to="/"
                        search={f.key ? { status: f.key } : {}}
                        aria-current={active ? "page" : undefined}
                        className={cn(
                          "flex items-center gap-1.5 py-2.5 text-[0.8125rem] text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
                          active &&
                            "text-foreground shadow-[inset_0_-2px_var(--primary)]",
                        )}
                      >
                        <span>{f.label}</span>
                        <strong className="text-xs font-normal tabular-nums">
                          {countForFilter(f.key)}
                        </strong>
                      </Link>
                    );
                  })}
                </nav>
              ) : null}

              {sessionsQuery.isPending ? (
                <div className="mt-3 grid gap-2">
                  <div className="h-11 animate-pulse rounded-lg bg-secondary/70" />
                  <div className="h-11 animate-pulse rounded-lg bg-secondary/50" />
                  <div className="h-11 animate-pulse rounded-lg bg-secondary/40" />
                </div>
              ) : sessionsQuery.isError ? (
                <p className="py-4 text-sm text-muted-foreground">
                  Session data is unavailable.{" "}
                  <button
                    type="button"
                    onClick={() => void sessionsQuery.refetch()}
                    className="cursor-pointer text-primary underline underline-offset-4"
                  >
                    Try again
                  </button>
                </p>
              ) : !hasSessions ? (
                <div className="grid min-h-32 content-center justify-items-center gap-1 py-4 text-center">
                  <svg
                    viewBox="0 0 48 40"
                    aria-hidden="true"
                    className="mb-2 h-10 w-12 fill-secondary stroke-muted-foreground stroke-[1.5]"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  >
                    <rect x="5" y="4" width="38" height="30" rx="5" />
                    <path d="M5 12h38M11 8h.1M15 8h.1M19 8h.1" />
                    <path
                      d="m14 19 5 4-5 4m10 0h9"
                      className="fill-none stroke-foreground"
                    />
                  </svg>
                  <strong className="font-medium text-foreground">
                    No sessions yet
                  </strong>
                  <p className="max-w-sm text-[0.8125rem] text-balance text-muted-foreground">
                    Choose a project in the Mobius app to start a session.
                  </p>
                </div>
              ) : visibleRows.length === 0 ? (
                <p className="py-4 text-sm text-muted-foreground">
                  No matching sessions.{" "}
                  <Link
                    to="/"
                    className="text-primary underline underline-offset-4"
                  >
                    Show all sessions
                  </Link>
                </p>
              ) : (
                <div>
                  {visibleRows.map((session) => (
                    <Link
                      key={session.id}
                      to="/projects/$projectId/sessions/$sessionId"
                      params={{
                        projectId: session.project_id,
                        sessionId: session.id,
                      }}
                      className="group grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-0.5 border-b border-border/60 py-2.5 transition-colors last:border-b-0 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring @[36rem]:grid-cols-[minmax(0,1fr)_7.5rem_4.5rem] @[48rem]:grid-cols-[minmax(0,1fr)_26%_8rem_4.5rem]"
                    >
                      <strong className="block truncate font-medium text-foreground transition-colors group-hover:text-primary">
                        {session.title}
                      </strong>
                      <span className="col-start-1 truncate text-xs text-muted-foreground @[48rem]:col-start-auto">
                        {session.project_name ?? ""}
                        {session.pull_request && session.pull_request.number > 0
                          ? ` · PR #${session.pull_request.number}`
                          : ""}
                      </span>
                      <span className="col-start-2 row-start-1 flex items-center justify-end text-xs text-muted-foreground @[36rem]:col-start-auto @[36rem]:row-start-auto @[36rem]:justify-start">
                        <span
                          aria-hidden="true"
                          className={cn(
                            "mr-2 inline-block size-1.5 shrink-0 rounded-full",
                            lifecycleDotClass(session.lifecycle),
                          )}
                        />
                        {shortLifecycleLabel(session.lifecycle)}
                      </span>
                      <time
                        dateTime={session.updated_at}
                        className="col-start-2 row-start-2 text-right text-xs text-muted-foreground tabular-nums @[36rem]:col-start-auto @[36rem]:row-start-auto"
                      >
                        {formatRelativeTime(session.updated_at)}
                      </time>
                    </Link>
                  ))}
                </div>
              )}

              {hasSessions && (safePage > 1 || hasMore) ? (
                <footer className="mt-2 flex items-center justify-between gap-2 pt-1">
                  {safePage > 1 ? (
                    <Link
                      to="/"
                      search={{
                        ...(status ? { status } : {}),
                        ...(safePage - 1 > 1 ? { page: safePage - 1 } : {}),
                      }}
                      className="text-xs text-muted-foreground transition-colors hover:text-primary"
                    >
                      ← Newer
                    </Link>
                  ) : (
                    <span />
                  )}
                  {hasMore ? (
                    <Link
                      to="/"
                      search={{
                        ...(status ? { status } : {}),
                        page: safePage + 1,
                      }}
                      className="ml-auto text-xs text-muted-foreground transition-colors hover:text-primary"
                    >
                      Older →
                    </Link>
                  ) : null}
                </footer>
              ) : null}
            </section>

            {/* Recent Projects Panel */}
            <section
              aria-labelledby="dash-projects-heading"
              className="@container min-w-0 rounded-2xl border border-border bg-card p-5 @[68rem]:p-6"
            >
              <header className="flex flex-wrap items-center justify-between gap-2">
                <h3
                  id="dash-projects-heading"
                  className="text-base font-semibold tracking-tight"
                >
                  Projects
                </h3>
                {projects.length > 0 ? (
                  <Link
                    to="/projects"
                    search={{ view: "projects" }}
                    className="text-xs text-muted-foreground transition-colors hover:text-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                  >
                    View all →
                  </Link>
                ) : null}
              </header>

              {projectsQuery.isPending ? (
                <div className="mt-3 grid gap-2">
                  <div className="h-10 animate-pulse rounded-lg bg-secondary/70" />
                  <div className="h-10 animate-pulse rounded-lg bg-secondary/50" />
                </div>
              ) : projectsQuery.isError ? (
                <p className="py-4 text-sm text-muted-foreground">
                  Project data is unavailable.
                </p>
              ) : projects.length === 0 ? (
                <div className="grid min-h-32 content-center justify-items-center gap-1 py-4 text-center">
                  <svg
                    viewBox="0 0 48 40"
                    aria-hidden="true"
                    className="mb-2 h-10 w-12 fill-secondary stroke-muted-foreground stroke-[1.5]"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  >
                    <path d="M5 29V9a4 4 0 0 1 4-4h11l5 5h14a4 4 0 0 1 4 4v15" />
                    <rect x="5" y="15" width="38" height="20" rx="4" />
                    <path
                      d="M12 22h10"
                      className="fill-none stroke-foreground"
                    />
                  </svg>
                  <strong className="font-medium text-foreground">
                    No projects yet
                  </strong>
                  <p className="max-w-sm text-[0.8125rem] text-balance text-muted-foreground">
                    Manage access to private repositories in{" "}
                    <Link
                      to="/settings/git"
                      className="text-primary underline decoration-input underline-offset-4 hover:text-primary"
                    >
                      Git providers
                    </Link>
                    .
                  </p>
                </div>
              ) : (
                <div className="mt-2 divide-y divide-border/60">
                  {projects.map((project) => (
                    <Link
                      key={project.id}
                      to="/projects"
                      search={{ view: "sessions", project: project.id }}
                      className="group grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-3 py-2 font-medium transition-colors hover:text-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring @[24rem]:grid-cols-[auto_minmax(0,1fr)_6rem_5rem]"
                    >
                      <span className="grid size-7 place-items-center rounded-lg bg-secondary text-muted-foreground transition-colors group-hover:text-primary">
                        <Folder
                          className="size-4 stroke-[1.6]"
                          aria-hidden="true"
                        />
                      </span>
                      <span className="truncate">{project.name}</span>
                      <span className="text-xs font-normal text-muted-foreground tabular-nums">
                        {formatSessionCount(project.session_count)}
                      </span>
                      {project.last_activity_at ? (
                        <span className="hidden text-right text-xs font-normal text-muted-foreground tabular-nums @[24rem]:inline">
                          <span className="sr-only">Last active </span>
                          {formatRelativeTime(project.last_activity_at)}
                        </span>
                      ) : (
                        <span className="hidden @[24rem]:inline" />
                      )}
                    </Link>
                  ))}
                </div>
              )}
            </section>
          </div>

          {/* Pairing panel stays outside the session polling region so scans are uninterrupted */}
          <PairDevicePanel variant="dashboard" />
        </div>
      </div>
    </AdminPage>
  );
}
