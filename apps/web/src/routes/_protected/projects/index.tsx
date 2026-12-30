import { createFileRoute } from "@tanstack/react-router";
import { AdminPage } from "@/features/navigation";

export interface ProjectsSearch {
  view?: "sessions" | "projects";
  q?: string;
  project?: string;
  sort?: string;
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
      typeof search.sort === "string" && search.sort ? search.sort : undefined,
  }),
  component: ProjectsPlaceholder,
});

function ProjectsPlaceholder() {
  return (
    <AdminPage title="Projects" width="wide">
      <p className="text-sm text-muted-foreground">
        Projects and sessions browser arrives in Block 6.
      </p>
    </AdminPage>
  );
}
