import { useEffect, useMemo, useState } from "react";
import type { Project, Session } from "@mobius/api";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import {
  Folder,
  Pencil,
  Play,
  Search,
  Star,
  StarOff,
  Trash2,
  X,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  AdminPage,
  SessionStatusDot,
  useAdminShell,
  useDeleteSessionMutation,
  useToggleSessionStarMutation,
} from "@/features/navigation";
import {
  formatRelativeTime,
  prStateLabel,
  sessionStatusLabel,
} from "@/lib/format";
import {
  allProjectsQueryOptions,
  browserSessionsInfiniteQueryOptions,
  useBulkSessionsMutation,
  useDeleteProjectMutation,
  type ProjectsSort,
} from "../queries";

const SORT_OPTIONS: { value: ProjectsSort; label: string }[] = [
  { value: "recent", label: "Recently active" },
  { value: "recent_asc", label: "Least recently active" },
  { value: "newest", label: "Newest" },
  { value: "oldest", label: "Oldest" },
  { value: "title", label: "Title (A–Z)" },
  { value: "project", label: "Project (A–Z)" },
];

interface ProjectsPageProps {
  view?: "sessions" | "projects";
  query: string;
  projectId: string;
  sort: ProjectsSort;
}

export function ProjectsPage({
  view,
  query,
  projectId,
  sort,
}: ProjectsPageProps) {
  const navigate = useNavigate();
  const { openRenameSession, openConfirm } = useAdminShell();

  const [searchInput, setSearchInput] = useState(query);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());

  const projectsQuery = useQuery(allProjectsQueryOptions());
  const sessionsQuery = useInfiniteQuery(
    browserSessionsInfiniteQueryOptions({ query, projectId, sort }),
  );
  const deleteProject = useDeleteProjectMutation();
  const deleteSession = useDeleteSessionMutation();
  const toggleStar = useToggleSessionStarMutation();
  const bulkMutation = useBulkSessionsMutation();

  // Debounce search query into URL params.
  useEffect(() => {
    const trimmed = searchInput.trim();
    if (trimmed === query) return;
    const timer = window.setTimeout(() => {
      void navigate({
        to: "/projects",
        search: {
          ...(view ? { view } : {}),
          ...(trimmed ? { q: trimmed } : {}),
          ...(projectId ? { project: projectId } : {}),
          ...(sort !== "recent" ? { sort } : {}),
        },
        replace: true,
      });
    }, 250);
    return () => window.clearTimeout(timer);
  }, [navigate, projectId, query, searchInput, sort, view]);

  const projects = useMemo(
    () => projectsQuery.data ?? [],
    [projectsQuery.data],
  );
  const sessions = useMemo(() => {
    const seen = new Set<string>();
    const out: Session[] = [];
    for (const page of sessionsQuery.data?.pages ?? []) {
      for (const s of page.sessions) {
        if (seen.has(s.id)) continue;
        seen.add(s.id);
        out.push(s);
      }
    }
    return out;
  }, [sessionsQuery.data]);

  const totalSessions = sessionsQuery.data?.pages[0]?.total ?? sessions.length;
  const isDirectory =
    view === "projects" ||
    (view !== "sessions" &&
      !sessionsQuery.isPending &&
      sessions.length === 0 &&
      !query &&
      !projectId);

  const filteredProjects = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return projects;
    return projects.filter(
      (p) =>
        p.name.toLowerCase().includes(q) ||
        (p.repository_url ?? "").toLowerCase().includes(q),
    );
  }, [projects, query]);

  const visibleSelectedIds = useMemo(() => {
    const existing = new Set(sessions.map((s) => s.id));
    return Array.from(selectedIds).filter((id) => existing.has(id));
  }, [selectedIds, sessions]);

  const allSelected =
    sessions.length > 0 && visibleSelectedIds.length === sessions.length;

  function toggleOne(id: string, checked: boolean) {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  }

  function toggleAll(checked: boolean) {
    if (checked) {
      setSelectedIds(new Set(sessions.map((s) => s.id)));
    } else {
      setSelectedIds(new Set());
    }
  }

  function runBulk(action: "start" | "star" | "unstar" | "delete") {
    if (visibleSelectedIds.length === 0) return;

    if (action === "start") {
      const startable = sessions
        .filter(
          (s) =>
            visibleSelectedIds.includes(s.id) &&
            (s.lifecycle === "idle" || s.lifecycle === "failed"),
        )
        .map((s) => s.id);
      if (startable.length === 0) return;
      bulkMutation.mutate(
        { action: "start", sessionIds: startable },
        { onSuccess: () => setSelectedIds(new Set()) },
      );
      return;
    }

    if (action === "delete") {
      openConfirm({
        title: "Delete selected sessions",
        description: `Delete ${visibleSelectedIds.length} selected ${visibleSelectedIds.length === 1 ? "session" : "sessions"}? Their sandboxes and workspaces will be removed.`,
        confirmLabel: "Delete",
        variant: "destructive",
        onConfirm: async () => {
          await bulkMutation.mutateAsync({
            action: "delete",
            sessionIds: visibleSelectedIds,
          });
          setSelectedIds(new Set());
        },
      });
      return;
    }

    bulkMutation.mutate(
      { action, sessionIds: visibleSelectedIds },
      { onSuccess: () => setSelectedIds(new Set()) },
    );
  }

  function handleDeleteProject(p: Project) {
    openConfirm({
      title: `Delete ${p.name}`,
      description: `Delete “${p.name}” and all ${p.session_count} of its ${p.session_count === 1 ? "session" : "sessions"}? Sandboxes and clones are removed.`,
      confirmLabel: "Delete project",
      variant: "destructive",
      onConfirm: async () => {
        await deleteProject.mutateAsync(p.id);
      },
    });
  }

  function handleDeleteSession(s: Session) {
    openConfirm({
      title: "Delete session",
      description: `Delete “${s.title}”? Its sandbox and workspace are removed.`,
      confirmLabel: "Delete session",
      variant: "destructive",
      onConfirm: async () => {
        await deleteSession.mutateAsync(s.id);
      },
    });
  }

  const tabs =
    projects.length > 0 ? (
      <nav className="flex items-center gap-1" aria-label="Browse projects">
        <Link
          to="/projects"
          search={{
            view: "sessions",
            ...(query ? { q: query } : {}),
            ...(projectId ? { project: projectId } : {}),
            ...(sort !== "recent" ? { sort } : {}),
          }}
          aria-current={!isDirectory ? "page" : undefined}
          className={cn(
            "relative flex h-12 items-center px-2.5 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
            !isDirectory &&
              "text-foreground after:absolute after:inset-x-1 after:bottom-0 after:h-0.5 after:bg-primary",
          )}
        >
          Sessions
        </Link>
        <Link
          to="/projects"
          search={{
            view: "projects",
            ...(query ? { q: query } : {}),
          }}
          aria-current={isDirectory ? "page" : undefined}
          className={cn(
            "relative flex h-12 items-center px-2.5 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
            isDirectory &&
              "text-foreground after:absolute after:inset-x-1 after:bottom-0 after:h-0.5 after:bg-primary",
          )}
        >
          Repositories
        </Link>
      </nav>
    ) : null;

  const actions =
    projects.length > 0 ? (
      <div className="flex flex-wrap items-center gap-2 py-1.5">
        <div className="relative w-52 sm:w-64">
          <Search
            className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground"
            aria-hidden="true"
          />
          <Input
            type="search"
            value={searchInput}
            onChange={(e) => setSearchInput(e.target.value)}
            maxLength={200}
            placeholder={
              isDirectory
                ? "Search repositories"
                : "Search sessions and projects"
            }
            aria-label={
              isDirectory
                ? "Search repositories"
                : "Search sessions and projects"
            }
            className="h-8 pl-8 text-xs"
          />
        </div>

        {!isDirectory ? (
          <>
            <Select
              value={projectId || "__all__"}
              onValueChange={(value) => {
                const nextProject = value === "__all__" ? undefined : value;
                void navigate({
                  to: "/projects",
                  search: {
                    view: "sessions",
                    ...(query ? { q: query } : {}),
                    ...(nextProject ? { project: nextProject } : {}),
                    ...(sort !== "recent" ? { sort } : {}),
                  },
                });
              }}
            >
              <SelectTrigger className="h-8 w-40 text-xs" aria-label="Project">
                <SelectValue placeholder="All projects" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="__all__">All projects</SelectItem>
                {projects.map((p) => (
                  <SelectItem key={p.id} value={p.id}>
                    {p.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>

            <Select
              value={sort}
              onValueChange={(value) => {
                const nextSort = value as ProjectsSort;
                void navigate({
                  to: "/projects",
                  search: {
                    view: "sessions",
                    ...(query ? { q: query } : {}),
                    ...(projectId ? { project: projectId } : {}),
                    ...(nextSort !== "recent" ? { sort: nextSort } : {}),
                  },
                });
              }}
            >
              <SelectTrigger className="h-8 w-44 text-xs" aria-label="Sort by">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {SORT_OPTIONS.map((opt) => (
                  <SelectItem key={opt.value} value={opt.value}>
                    {opt.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </>
        ) : null}
      </div>
    ) : null;

  return (
    <AdminPage title="Projects" width="wide" tabs={tabs} actions={actions}>
      {projectsQuery.isPending ? (
        <div className="grid gap-2">
          <div className="h-12 animate-pulse rounded-xl bg-card" />
          <div className="h-12 animate-pulse rounded-xl bg-card" />
          <div className="h-12 animate-pulse rounded-xl bg-card" />
        </div>
      ) : projects.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          Create a project in the Mobius app to see its sessions here.
        </p>
      ) : isDirectory ? (
        <section className="grid min-w-0 gap-3">
          <p className="text-xs text-muted-foreground" role="status">
            {filteredProjects.length}{" "}
            {filteredProjects.length === 1 ? "repository" : "repositories"}
          </p>

          {filteredProjects.length === 0 ? (
            <p className="py-6 text-sm text-muted-foreground">
              Nothing matches. Try a different search.
            </p>
          ) : (
            <div className="overflow-hidden rounded-xl border border-border bg-card">
              <div className="hidden grid-cols-[minmax(0,1.2fr)_minmax(0,1.5fr)_6rem_2.5rem] items-center gap-4 border-b border-border px-4 py-2.5 text-xs font-medium text-muted-foreground sm:grid">
                <span>Project</span>
                <span>Repository</span>
                <span className="text-right">Sessions</span>
                <span />
              </div>
              <ul className="divide-y divide-border/70">
                {filteredProjects.map((project) => (
                  <li
                    key={project.id}
                    className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-3 px-4 py-3 transition-colors hover:bg-muted/50 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1.5fr)_6rem_2.5rem]"
                  >
                    <Link
                      to="/projects"
                      search={{ view: "sessions", project: project.id }}
                      className="flex min-w-0 items-center gap-2.5 font-medium text-foreground hover:text-primary"
                    >
                      <Folder
                        className="size-4 shrink-0 text-muted-foreground"
                        aria-hidden="true"
                      />
                      <span className="truncate">{project.name}</span>
                    </Link>

                    <span className="hidden truncate font-mono text-xs text-muted-foreground sm:block">
                      {project.repository_url || "—"}
                    </span>

                    <span className="hidden text-right text-xs text-muted-foreground tabular-nums sm:block">
                      {project.session_count}
                    </span>

                    <button
                      type="button"
                      onClick={() => handleDeleteProject(project)}
                      aria-label={`Delete ${project.name}`}
                      title="Delete project"
                      className="grid size-7 cursor-pointer place-items-center justify-self-end rounded-md text-muted-foreground transition-colors hover:bg-destructive/15 hover:text-destructive focus-visible:outline-2 focus-visible:outline-ring"
                    >
                      <Trash2 className="size-3.5" aria-hidden="true" />
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </section>
      ) : (
        <section className="grid min-w-0 gap-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs text-muted-foreground" role="status">
              {totalSessions} {totalSessions === 1 ? "session" : "sessions"}
            </p>

            {visibleSelectedIds.length > 0 ? (
              <div
                role="group"
                aria-label="Selected session actions"
                className="flex items-center gap-1 rounded-lg border border-border bg-card px-2 py-1"
              >
                <span className="mr-1.5 text-xs font-medium tabular-nums">
                  {visibleSelectedIds.length} selected
                </span>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  disabled={bulkMutation.isPending}
                  onClick={() => runBulk("start")}
                  title="Start stopped or failed sessions"
                  aria-label="Start stopped or failed sessions"
                >
                  <Play className="size-3.5" />
                </Button>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  disabled={bulkMutation.isPending}
                  onClick={() => runBulk("star")}
                  title="Star selected sessions"
                  aria-label="Star selected sessions"
                >
                  <Star className="size-3.5" />
                </Button>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  disabled={bulkMutation.isPending}
                  onClick={() => runBulk("unstar")}
                  title="Unstar selected sessions"
                  aria-label="Unstar selected sessions"
                >
                  <StarOff className="size-3.5" />
                </Button>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  disabled={bulkMutation.isPending}
                  onClick={() => runBulk("delete")}
                  title="Delete selected sessions"
                  aria-label="Delete selected sessions"
                  className="text-destructive hover:text-destructive"
                >
                  <Trash2 className="size-3.5" />
                </Button>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  onClick={() => setSelectedIds(new Set())}
                  title="Clear selection"
                  aria-label="Clear selection"
                >
                  <X className="size-3.5" />
                </Button>
              </div>
            ) : null}
          </div>

          {sessionsQuery.isPending ? (
            <div className="grid gap-2">
              <div className="h-12 animate-pulse rounded-xl bg-card" />
              <div className="h-12 animate-pulse rounded-xl bg-card" />
            </div>
          ) : sessions.length === 0 ? (
            <p className="py-6 text-sm text-muted-foreground">
              Nothing matches. Try a different search or filter.
            </p>
          ) : (
            <div className="overflow-hidden rounded-xl border border-border bg-card">
              <div className="hidden grid-cols-[1.5rem_minmax(0,1.5fr)_minmax(0,0.8fr)_7rem_5.5rem_5.5rem] items-center gap-3 border-b border-border px-4 py-2.5 text-xs font-medium text-muted-foreground md:grid">
                <Checkbox
                  checked={allSelected}
                  onCheckedChange={(checked) => toggleAll(Boolean(checked))}
                  aria-label="Select all sessions"
                />
                <span>Session</span>
                <span>Project</span>
                <span>Status</span>
                <span className="text-right">Activity</span>
                <span />
              </div>

              <ul className="divide-y divide-border/70">
                {sessions.map((session) => {
                  const checked = selectedIds.has(session.id);
                  return (
                    <li
                      key={session.id}
                      className="grid grid-cols-[1.5rem_minmax(0,1fr)_auto] items-center gap-3 px-4 py-2.5 transition-colors hover:bg-muted/50 md:grid-cols-[1.5rem_minmax(0,1.5fr)_minmax(0,0.8fr)_7rem_5.5rem_5.5rem]"
                    >
                      <Checkbox
                        checked={checked}
                        onCheckedChange={(val) =>
                          toggleOne(session.id, Boolean(val))
                        }
                        aria-label={`Select ${session.title}`}
                      />

                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <Link
                            to="/projects/$projectId/sessions/$sessionId"
                            params={{
                              projectId: session.project_id,
                              sessionId: session.id,
                            }}
                            className="truncate text-sm font-medium text-foreground hover:text-primary"
                          >
                            {session.title}
                          </Link>
                          {session.pull_request &&
                          session.pull_request.number > 0 ? (
                            <span
                              className="shrink-0 rounded border border-border px-1.5 py-0.5 font-mono text-[0.65rem] text-muted-foreground tabular-nums"
                              title={`Pull Request #${session.pull_request.number} (${prStateLabel(session.pull_request.state)})`}
                            >
                              #{session.pull_request.number}
                            </span>
                          ) : null}
                        </div>
                        <span className="block truncate text-xs text-muted-foreground md:hidden">
                          {session.project_name} ·{" "}
                          {formatRelativeTime(session.updated_at)}
                        </span>
                      </div>

                      <span className="hidden truncate text-xs text-muted-foreground md:block">
                        {session.project_name ?? "—"}
                      </span>

                      <span className="hidden items-center gap-2 text-xs text-muted-foreground md:flex">
                        <SessionStatusDot lifecycle={session.lifecycle} />
                        <span className="truncate">
                          {sessionStatusLabel(session.lifecycle).replace(
                            /^Sandbox /,
                            "",
                          )}
                        </span>
                      </span>

                      <time
                        dateTime={session.updated_at}
                        className="hidden text-right text-xs text-muted-foreground tabular-nums md:block"
                      >
                        {formatRelativeTime(session.updated_at)}
                      </time>

                      <div className="flex items-center justify-end gap-0.5">
                        <button
                          type="button"
                          onClick={() =>
                            toggleStar.mutate({
                              sessionId: session.id,
                              starred: !session.starred,
                            })
                          }
                          aria-label={
                            session.starred ? "Unstar session" : "Star session"
                          }
                          title={session.starred ? "Unstar" : "Star"}
                          className="grid size-7 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground"
                        >
                          <Star
                            className={cn(
                              "size-3.5",
                              session.starred && "fill-star text-star",
                            )}
                            aria-hidden="true"
                          />
                        </button>
                        <button
                          type="button"
                          onClick={() =>
                            openRenameSession({
                              id: session.id,
                              title: session.title,
                            })
                          }
                          aria-label={`Rename ${session.title}`}
                          title="Rename"
                          className="grid size-7 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground"
                        >
                          <Pencil className="size-3.5" aria-hidden="true" />
                        </button>
                        <button
                          type="button"
                          onClick={() => handleDeleteSession(session)}
                          aria-label={`Delete ${session.title}`}
                          title="Delete"
                          className="grid size-7 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-destructive/15 hover:text-destructive"
                        >
                          <Trash2 className="size-3.5" aria-hidden="true" />
                        </button>
                      </div>
                    </li>
                  );
                })}
              </ul>
            </div>
          )}

          {sessionsQuery.hasNextPage ? (
            <div className="flex justify-center pt-1">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={sessionsQuery.isFetchingNextPage}
                onClick={() => void sessionsQuery.fetchNextPage()}
              >
                {sessionsQuery.isFetchingNextPage
                  ? "Loading…"
                  : "Load more sessions"}
              </Button>
            </div>
          ) : null}
        </section>
      )}
    </AdminPage>
  );
}
