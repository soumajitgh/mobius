import type { Project } from "../hooks/use-projects";
export const filters = [
  { id: "all", label: "All projects" },
  { id: "starred", label: "Starred" },
  { id: "sessions", label: "With sessions" },
  { id: "empty", label: "Without sessions" },
  { id: "repo", label: "With repository" },
] as const;
export const sorts = [
  { id: "recent", label: "Recently active" },
  { id: "name", label: "Name (A–Z)" },
  { id: "sessions", label: "Most sessions" },
  { id: "newest", label: "Newest first" },
  { id: "oldest", label: "Oldest first" },
] as const;

export type ProjectFilter = (typeof filters)[number]["id"];
export type ProjectSort = (typeof sorts)[number]["id"];

export function visibleProjects(
  projects: Project[],
  search: string,
  filter: ProjectFilter,
  sort: ProjectSort,
) {
  const term = search.trim().toLowerCase();
  const matches = projects.filter((p) => {
    if (filter === "starred" && !p.starred) return false;
    if (filter === "sessions" && !p.session_count) return false;
    if (filter === "empty" && p.session_count) return false;
    if (filter === "repo" && !p.repository_url) return false;
    return (
      !term ||
      [p.name, p.repository_url, p.description].some((field) =>
        field.toLowerCase().includes(term),
      )
    );
  });
  // The server already orders recent activity with starred projects first.
  switch (sort) {
    case "recent":
      return matches;
    case "sessions":
      return matches.sort((a, b) => b.session_count - a.session_count);
    case "name":
      return matches.sort((a, b) =>
        a.name.localeCompare(b.name, undefined, {
          sensitivity: "base",
          numeric: true,
        }),
      );
    case "newest":
      return matches.sort(
        (a, b) => Date.parse(b.created_at) - Date.parse(a.created_at),
      );
    case "oldest":
      return matches.sort(
        (a, b) => Date.parse(a.created_at) - Date.parse(b.created_at),
      );
  }
}

/** The API orders recent projects by the later project or session edit. */
export function projectDate(project: Project, sort: ProjectSort) {
  if (sort === "name" || sort === "sessions") return null;
  if (sort !== "recent") return project.created_at;
  const last = project.last_activity_at;
  return last && Date.parse(last) > Date.parse(project.updated_at)
    ? last
    : project.updated_at;
}
