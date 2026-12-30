import { createFileRoute } from "@tanstack/react-router";
import { ProjectsPage, type ProjectsSort } from "@/features/projects";

const VALID_SORTS = new Set<ProjectsSort>([
  "recent",
  "recent_asc",
  "newest",
  "oldest",
  "title",
  "project",
]);

export interface ProjectsSearch {
  view?: "sessions" | "projects";
  q?: string;
  project?: string;
  sort?: ProjectsSort;
}

export const Route = createFileRoute("/_protected/projects/")({
  validateSearch: (search: Record<string, unknown>): ProjectsSearch => ({
    view:
      search.view === "projects" || search.view === "sessions"
        ? search.view
        : undefined,
    q: typeof search.q === "string" && search.q ? search.q : undefined,
    project:
      typeof search.project === "string" && search.project
        ? search.project
        : undefined,
    sort:
      typeof search.sort === "string" &&
      VALID_SORTS.has(search.sort as ProjectsSort)
        ? (search.sort as ProjectsSort)
        : undefined,
  }),
  component: ProjectsRouteComponent,
});

function ProjectsRouteComponent() {
  const { view, q, project, sort } = Route.useSearch();
  return (
    <ProjectsPage
      view={view}
      query={q ?? ""}
      projectId={project ?? ""}
      sort={sort ?? "recent"}
    />
  );
}
