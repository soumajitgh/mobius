import type { ProjectSession, SessionSort } from "../hooks/use-projects";

/** Use calendar boundaries so even a daylight-saving change keeps days separate. */
export function dateGroup(iso: string, now = Date.now()): string {
  const date = new Date(iso);
  if (!Number.isFinite(date.getTime())) return "Earlier";
  const today = new Date(now);
  if (date.toDateString() === today.toDateString()) return "Today";
  const yesterday = new Date(now);
  yesterday.setDate(today.getDate() - 1);
  if (date.toDateString() === yesterday.toDateString()) return "Yesterday";
  return date.toLocaleDateString([], {
    weekday: "short",
    month: "short",
    day: "numeric",
    year: date.getFullYear() === today.getFullYear() ? undefined : "numeric",
  });
}

export function sessionClock(iso: string) {
  const date = new Date(iso);
  return Number.isFinite(date.getTime())
    ? date.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })
    : "";
}

export function sessionTime(s: ProjectSession, sort: SessionSort) {
  return sort === "recent" ? s.updated_at : s.created_at;
}

// Keep the API's cursor order, including sessions on the same day across pages.
export function groupSessions(
  sessions: readonly ProjectSession[],
  sort: SessionSort,
  now = Date.now(),
) {
  const groups: { title: string; data: ProjectSession[] }[] = [];
  for (const session of sessions) {
    const title = dateGroup(sessionTime(session, sort), now);
    const last = groups.at(-1);
    if (last?.title === title) last.data.push(session);
    else groups.push({ title, data: [session] });
  }
  return groups;
}

export function sessionListState({
  offline,
  count,
  pending,
  error,
  placeholder,
  searching,
  filtered,
}: {
  offline: boolean;
  count: number;
  pending: boolean;
  error: boolean;
  placeholder: boolean;
  searching: boolean;
  filtered: boolean;
}) {
  if (offline && (placeholder || !count)) return "offline";
  if (count) return "rows";
  if (pending || placeholder) return "loading";
  if (error) return "error";
  if (searching) return "noMatches";
  if (filtered) return "filtered";
  return "empty";
}
