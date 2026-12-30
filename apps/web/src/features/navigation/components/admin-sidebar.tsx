import { useEffect, useMemo, useRef } from "react";
import type { Session } from "@mobius/api";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import {
  Link,
  useLocation,
  useNavigate,
  type LinkProps,
} from "@tanstack/react-router";
import { cn } from "cn";
import {
  Activity,
  Folder,
  LayoutDashboard,
  MonitorSmartphone,
  MoreVertical,
  PanelLeft,
  Pencil,
  Settings,
  Star,
  Trash2,
} from "lucide-react";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import {
  formatRelativeTime,
  prStateLabel,
  sessionStatusLabel,
} from "@/lib/format";
import { useUIStore } from "@/stores/ui-store";
import {
  sidebarProjectsQueryOptions,
  sidebarSessionsInfiniteQueryOptions,
  useDeleteSessionMutation,
  useToggleSessionStarMutation,
} from "../queries";
import { useAdminShell } from "./admin-shell-context";
import { SessionStatusDot } from "./session-status-dot";

function isEditableElement(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return Boolean(
    target.closest(
      'input, textarea, select, [contenteditable]:not([contenteditable="false"]), .xterm',
    ),
  );
}

interface NavItemProps {
  to: LinkProps["to"];
  label: string;
  active: boolean;
  collapsed: boolean;
  mobileOnly?: boolean;
  icon: React.ReactNode;
}

function SidebarNavLink({
  to,
  label,
  active,
  collapsed,
  mobileOnly = false,
  icon,
}: NavItemProps) {
  const link = (
    <Link
      to={to}
      aria-current={active ? "page" : undefined}
      className={cn(
        "flex min-h-8 w-full cursor-pointer items-center justify-center gap-2 rounded-md px-2 py-1 text-sm font-medium text-muted-foreground transition-colors outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-sidebar-ring md:justify-start",
        "hover:bg-[color-mix(in_srgb,var(--sidebar-accent)_50%,var(--sidebar))] hover:text-foreground",
        active &&
          "bg-sidebar-accent text-sidebar-accent-foreground hover:bg-sidebar-accent hover:text-sidebar-accent-foreground",
        collapsed && "md:justify-center md:px-0",
        mobileOnly && "md:hidden",
      )}
    >
      <span className="shrink-0 [&_svg]:size-[1.125rem] [&_svg]:stroke-[1.65]">
        {icon}
      </span>
      <span
        className={cn(
          "sr-only truncate md:not-sr-only",
          collapsed && "md:sr-only",
        )}
      >
        {label}
      </span>
    </Link>
  );

  if (!collapsed) {
    return link;
  }

  return (
    <Tooltip>
      <TooltipTrigger asChild>{link}</TooltipTrigger>
      <TooltipContent side="right" className="hidden md:inline-flex">
        {label}
      </TooltipContent>
    </Tooltip>
  );
}

function prChipClass(state: string | undefined): string {
  switch (state) {
    case "open":
      return "border-status-ready/35 text-status-ready";
    case "merged":
      return "border-status-queued/35 text-status-queued";
    case "closed":
      return "border-destructive/35 text-destructive";
    default:
      return "border-border text-muted-foreground";
  }
}

interface SidebarSessionRowProps {
  session: Session;
  active: boolean;
  onRename: (session: Session) => void;
  onToggleStar: (session: Session) => void;
  onDelete: (session: Session) => void;
}

function SidebarSessionRow({
  session,
  active,
  onRename,
  onToggleStar,
  onDelete,
}: SidebarSessionRowProps) {
  const activity = formatRelativeTime(session.updated_at);
  const statusLabel = sessionStatusLabel(session.lifecycle);
  const pr = session.pull_request;

  return (
    <li className="group/row relative flex min-w-0 items-center">
      <Link
        to="/projects/$projectId/sessions/$sessionId"
        params={{ projectId: session.project_id, sessionId: session.id }}
        aria-current={active ? "page" : undefined}
        className={cn(
          "flex min-w-0 flex-1 items-center gap-2 rounded-md py-1.5 pr-12 pl-2 text-sm text-muted-foreground transition-colors outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-sidebar-ring",
          "hover:bg-[color-mix(in_srgb,var(--sidebar-accent)_50%,var(--sidebar))] hover:text-foreground",
          active &&
            "bg-sidebar-accent text-sidebar-accent-foreground hover:bg-sidebar-accent hover:text-sidebar-accent-foreground",
        )}
      >
        <span className="flex size-3.5 shrink-0 items-center justify-center">
          <SessionStatusDot lifecycle={session.lifecycle} />
        </span>

        <span className="grid min-w-0 flex-1 leading-tight">
          <span
            className={cn(
              "truncate text-[0.8125rem] font-medium",
              active ? "text-sidebar-accent-foreground" : "text-foreground",
            )}
          >
            {session.title}
          </span>
          <span className="mt-0.5 flex min-w-0 items-center gap-1 text-[0.7rem] text-muted-foreground">
            {session.project_name ? (
              <>
                <span className="min-w-0 truncate">{session.project_name}</span>
                <span aria-hidden="true">·</span>
              </>
            ) : null}
            <span className="shrink-0 tabular-nums">{activity}</span>
          </span>
        </span>

        {pr && pr.number > 0 ? (
          <span
            className={cn(
              "shrink-0 rounded border px-1 py-0.5 font-mono text-[0.65rem] leading-none tabular-nums group-focus-within/row:hidden group-hover/row:hidden",
              prChipClass(pr.state),
            )}
            title={`Pull Request #${pr.number} (${prStateLabel(pr.state)})`}
          >
            #{pr.number}
          </span>
        ) : null}

        {session.starred ? (
          <Star
            aria-hidden="true"
            className="size-3 shrink-0 fill-star text-star group-focus-within/row:hidden group-hover/row:hidden"
          />
        ) : null}

        {session.starred ? <span className="sr-only">, Pinned</span> : null}
        <span className="sr-only">, {statusLabel}</span>
      </Link>

      <div className="pointer-events-none absolute right-1 flex items-center gap-0.5 opacity-0 transition-opacity group-focus-within/row:pointer-events-auto group-focus-within/row:opacity-100 group-hover/row:pointer-events-auto group-hover/row:opacity-100">
        <button
          type="button"
          onClick={() => onRename(session)}
          aria-label={`Rename ${session.title}`}
          title="Rename"
          className="grid size-6 cursor-pointer place-items-center rounded text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-sidebar-ring"
        >
          <Pencil className="size-3.5" aria-hidden="true" />
        </button>

        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <button
              type="button"
              aria-label={`Actions for ${session.title}`}
              title="More actions"
              className="grid size-6 cursor-pointer place-items-center rounded text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-sidebar-ring"
            >
              <MoreVertical className="size-3.5" aria-hidden="true" />
            </button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-44">
            <DropdownMenuItem onSelect={() => onToggleStar(session)}>
              <Star
                className={cn(
                  "size-4",
                  session.starred && "fill-star text-star",
                )}
                aria-hidden="true"
              />
              {session.starred ? "Unstar session" : "Star session"}
            </DropdownMenuItem>
            <DropdownMenuItem
              variant="destructive"
              onSelect={() => onDelete(session)}
            >
              <Trash2 className="size-4" aria-hidden="true" />
              Delete session
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </li>
  );
}

export function AdminSidebar() {
  const location = useLocation();
  const navigate = useNavigate();
  const collapsed = useUIStore((state) => state.sidebarCollapsed);
  const toggleSidebar = useUIStore((state) => state.toggleSidebar);
  const { openRenameSession, openConfirm } = useAdminShell();

  const projectsQuery = useQuery(sidebarProjectsQueryOptions());
  const sessionsQuery = useInfiniteQuery(sidebarSessionsInfiniteQueryOptions());
  const toggleStar = useToggleSessionStarMutation();
  const deleteSession = useDeleteSessionMutation();

  const loadMoreRef = useRef<HTMLLIElement>(null);

  // Ctrl+B / Cmd+B toggles the desktop sidebar unless typing in an input.
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (
        event.key.toLowerCase() !== "b" ||
        !(event.ctrlKey || event.metaKey) ||
        event.altKey ||
        event.shiftKey
      ) {
        return;
      }
      if (isEditableElement(event.target)) return;
      if (!window.matchMedia("(min-width: 48rem)").matches) return;
      event.preventDefault();
      toggleSidebar();
    }

    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [toggleSidebar]);

  // Infinite scroll sentinel for recent sessions.
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = sessionsQuery;
  useEffect(() => {
    const sentinel = loadMoreRef.current;
    if (!sentinel || !hasNextPage || collapsed) return;

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting && !isFetchingNextPage) {
          void fetchNextPage();
        }
      },
      { rootMargin: "120px" },
    );

    observer.observe(sentinel);
    return () => observer.disconnect();
  }, [collapsed, hasNextPage, isFetchingNextPage, fetchNextPage]);

  const { pinnedSessions, recentSessions } = useMemo(() => {
    const seen = new Set<string>();
    const pinned: Session[] = [];
    const recent: Session[] = [];
    const pages = sessionsQuery.data?.pages ?? [];
    for (const page of pages) {
      for (const session of page.sessions) {
        if (seen.has(session.id)) continue;
        seen.add(session.id);
        if (session.starred) {
          pinned.push(session);
        } else {
          recent.push(session);
        }
      }
    }
    return { pinnedSessions: pinned, recentSessions: recent };
  }, [sessionsQuery.data]);

  const pathname = location.pathname;
  const searchParams = new URLSearchParams(location.searchStr);
  const selectedProjectFilter =
    pathname === "/projects" ? searchParams.get("project") : null;

  const isDashboard = pathname === "/";
  const isMonitoring = pathname.startsWith("/monitoring");
  const isProjects =
    pathname === "/projects" || pathname.startsWith("/projects/");
  const isDevices = pathname.startsWith("/devices");
  const isSettings = pathname.startsWith("/settings");

  const projects = projectsQuery.data?.projects ?? [];
  const moreProjects = projectsQuery.data?.moreProjects ?? false;
  const toggleLabel = collapsed ? "Expand sidebar" : "Collapse sidebar";

  function handleRename(session: Session) {
    openRenameSession({ id: session.id, title: session.title });
  }

  function handleToggleStar(session: Session) {
    toggleStar.mutate({ sessionId: session.id, starred: !session.starred });
  }

  function handleDelete(session: Session) {
    openConfirm({
      title: "Delete session",
      description: `Delete “${session.title}”? Its sandbox and workspace are removed.`,
      confirmLabel: "Delete session",
      variant: "destructive",
      onConfirm: async () => {
        await deleteSession.mutateAsync(session.id);
        if (pathname.includes(`/sessions/${session.id}`)) {
          await navigate({ to: "/", replace: true });
        }
      },
    });
  }

  return (
    <aside
      id="admin-sidebar"
      aria-label="Sidebar"
      className="shrink-0 bg-sidebar text-sidebar-foreground md:sticky md:top-0 md:flex md:h-dvh md:flex-col md:border-r md:border-sidebar-border"
    >
      <div
        className={cn(
          "flex h-12 min-w-0 shrink-0 items-center justify-between gap-2 border-b border-sidebar-border px-3",
          collapsed && "md:justify-center md:px-0",
        )}
      >
        <Link
          to="/"
          aria-label="Mobius dashboard"
          className={cn(
            "inline-flex h-8 items-center rounded-sm text-[1.375rem] leading-none font-extrabold tracking-[-0.048em] text-sidebar-foreground outline-none hover:opacity-85 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sidebar-ring",
            collapsed && "md:hidden",
          )}
        >
          mobius
        </Link>

        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              onClick={toggleSidebar}
              aria-controls="admin-sidebar"
              aria-expanded={!collapsed}
              aria-label={toggleLabel}
              className="hidden size-8 shrink-0 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors outline-none hover:bg-[color-mix(in_srgb,var(--sidebar-accent)_50%,var(--sidebar))] hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-sidebar-ring md:grid"
            >
              <PanelLeft
                className="size-[1.125rem] stroke-[1.65]"
                aria-hidden="true"
              />
            </button>
          </TooltipTrigger>
          <TooltipContent side="right">{toggleLabel} (Ctrl+B)</TooltipContent>
        </Tooltip>
      </div>

      <nav
        aria-label="Admin"
        className="fixed inset-x-0 bottom-0 z-20 flex min-h-12 items-center border-t border-sidebar-border bg-sidebar px-2 pt-1.5 pb-[calc(0.375rem+env(safe-area-inset-bottom))] md:static md:min-h-0 md:flex-1 md:flex-col md:items-stretch md:gap-1 md:border-t-0 md:p-2"
      >
        <SidebarNavLink
          to="/"
          label="Dashboard"
          active={isDashboard}
          collapsed={collapsed}
          icon={<LayoutDashboard aria-hidden="true" />}
        />
        <SidebarNavLink
          to="/monitoring"
          label="Monitoring"
          active={isMonitoring}
          collapsed={collapsed}
          icon={<Activity aria-hidden="true" />}
        />
        <SidebarNavLink
          to="/projects"
          label="Projects"
          active={isProjects}
          collapsed={collapsed}
          mobileOnly
          icon={<Folder aria-hidden="true" />}
        />
        <SidebarNavLink
          to="/devices"
          label="Connections"
          active={isDevices}
          collapsed={collapsed}
          icon={<MonitorSmartphone aria-hidden="true" />}
        />

        {!collapsed ? (
          <div className="hidden min-h-0 flex-1 flex-col gap-4 overflow-hidden border-t border-sidebar-border pt-2 md:-mx-2 md:mt-2 md:flex md:px-2">
            <section
              aria-labelledby="admin-nav-projects-title"
              className="flex max-h-[40%] min-h-0 shrink-0 flex-col gap-1"
            >
              <div className="flex items-center justify-between gap-2 px-2 py-0.5">
                <h2
                  id="admin-nav-projects-title"
                  className="text-xs font-medium text-muted-foreground"
                >
                  Projects
                </h2>
                <Link
                  to="/projects"
                  search={{ view: "projects" }}
                  className="text-xs text-muted-foreground transition-colors hover:text-primary focus-visible:outline-2 focus-visible:outline-sidebar-ring"
                >
                  {moreProjects ? "View all" : "Manage"}
                </Link>
              </div>

              <div className="min-h-0 overflow-y-auto">
                {projectsQuery.isPending ? (
                  <div className="grid gap-1 px-2 py-1">
                    <div className="h-6 animate-pulse rounded bg-secondary/70" />
                    <div className="h-6 animate-pulse rounded bg-secondary/50" />
                  </div>
                ) : projects.length === 0 ? (
                  <p className="mx-1 rounded-md border border-dashed border-border/80 px-3 py-2.5 text-center text-xs text-muted-foreground">
                    No projects yet
                  </p>
                ) : (
                  <ul
                    aria-labelledby="admin-nav-projects-title"
                    className="grid gap-0.5"
                  >
                    {projects.map((project) => {
                      const isProjectActive =
                        selectedProjectFilter === project.id;
                      return (
                        <li key={project.id}>
                          <Link
                            to="/projects"
                            search={{ view: "sessions", project: project.id }}
                            aria-current={isProjectActive ? "page" : undefined}
                            className={cn(
                              "flex min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-[0.8125rem] font-medium text-muted-foreground transition-colors outline-none hover:bg-[color-mix(in_srgb,var(--sidebar-accent)_50%,var(--sidebar))] hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-sidebar-ring",
                              isProjectActive &&
                                "bg-sidebar-accent text-sidebar-accent-foreground hover:bg-sidebar-accent hover:text-sidebar-accent-foreground",
                            )}
                          >
                            <Folder
                              className="size-4 shrink-0 stroke-[1.65]"
                              aria-hidden="true"
                            />
                            <span className="truncate">{project.name}</span>
                          </Link>
                        </li>
                      );
                    })}
                  </ul>
                )}
              </div>
            </section>

            <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto pb-1">
              {pinnedSessions.length > 0 ? (
                <section
                  aria-labelledby="admin-nav-pinned-title"
                  className="grid gap-1"
                >
                  <div className="flex items-center justify-between px-2 py-0.5">
                    <h2
                      id="admin-nav-pinned-title"
                      className="text-xs font-medium text-muted-foreground"
                    >
                      Pinned
                    </h2>
                  </div>
                  <ul
                    aria-labelledby="admin-nav-pinned-title"
                    className="grid gap-0.5"
                  >
                    {pinnedSessions.map((session) => (
                      <SidebarSessionRow
                        key={session.id}
                        session={session}
                        active={
                          pathname ===
                          `/projects/${session.project_id}/sessions/${session.id}`
                        }
                        onRename={handleRename}
                        onToggleStar={handleToggleStar}
                        onDelete={handleDelete}
                      />
                    ))}
                  </ul>
                </section>
              ) : null}

              <section
                aria-labelledby="admin-nav-recent-title"
                className="grid gap-1"
              >
                <div className="flex items-center justify-between px-2 py-0.5">
                  <h2
                    id="admin-nav-recent-title"
                    className="text-xs font-medium text-muted-foreground"
                  >
                    Recent sessions
                  </h2>
                </div>

                {sessionsQuery.isPending ? (
                  <div className="grid gap-1.5 px-2 py-1">
                    <div className="h-9 animate-pulse rounded bg-secondary/70" />
                    <div className="h-9 animate-pulse rounded bg-secondary/50" />
                  </div>
                ) : pinnedSessions.length === 0 &&
                  recentSessions.length === 0 ? (
                  <p className="mx-1 rounded-md border border-dashed border-border/80 px-3 py-2.5 text-center text-xs text-muted-foreground">
                    No sessions yet
                  </p>
                ) : (
                  <ul
                    aria-labelledby="admin-nav-recent-title"
                    className="grid gap-0.5"
                  >
                    {recentSessions.map((session) => (
                      <SidebarSessionRow
                        key={session.id}
                        session={session}
                        active={
                          pathname ===
                          `/projects/${session.project_id}/sessions/${session.id}`
                        }
                        onRename={handleRename}
                        onToggleStar={handleToggleStar}
                        onDelete={handleDelete}
                      />
                    ))}
                    {hasNextPage ? (
                      <li ref={loadMoreRef} className="px-2 py-1.5">
                        <button
                          type="button"
                          disabled={isFetchingNextPage}
                          onClick={() => void fetchNextPage()}
                          className="w-full cursor-pointer rounded-md py-1 text-center text-xs text-muted-foreground transition-colors hover:text-primary disabled:opacity-60"
                        >
                          {isFetchingNextPage
                            ? "Loading sessions…"
                            : "More sessions"}
                        </button>
                      </li>
                    ) : null}
                  </ul>
                )}
              </section>
            </div>
          </div>
        ) : (
          <div className="hidden md:block md:flex-1" />
        )}

        <div
          className={cn(
            "contents md:-mx-2 md:grid md:shrink-0 md:gap-1 md:border-t md:border-sidebar-border md:px-2 md:pt-2",
            collapsed && "md:px-1.5",
          )}
        >
          <SidebarNavLink
            to="/settings"
            label="Settings"
            active={isSettings}
            collapsed={collapsed}
            icon={<Settings aria-hidden="true" />}
          />
        </div>
      </nav>
    </aside>
  );
}
