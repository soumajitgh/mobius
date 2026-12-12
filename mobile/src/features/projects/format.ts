import { URL } from "react-native-url-polyfill";

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/**
 * Compact relative time for list rows, as in mail and chat lists:
 * "now", "4m", "3h", "2d", then a date.
 */
export function relativeTime(iso: string | null | undefined, now = Date.now()) {
  if (!iso) return "";
  const at = Date.parse(iso);
  if (!Number.isFinite(at)) return "";
  const diff = Math.max(0, now - at);
  if (diff < MINUTE) return "now";
  if (diff < HOUR) return `${Math.floor(diff / MINUTE)}m`;
  if (diff < DAY) return `${Math.floor(diff / HOUR)}h`;
  if (diff < 7 * DAY) return `${Math.floor(diff / DAY)}d`;
  const date = new Date(at);
  const sameYear = date.getFullYear() === new Date(now).getFullYear();
  return date.toLocaleDateString([], {
    month: "short",
    day: "numeric",
    year: sameYear ? undefined : "numeric",
  });
}

/** Spoken form of relativeTime for accessibility labels. */
export function spokenTime(iso: string | null | undefined, now = Date.now()) {
  if (!iso) return "";
  const at = Date.parse(iso);
  if (!Number.isFinite(at)) return "";
  const diff = Math.max(0, now - at);
  const plural = (n: number, unit: string) =>
    `${n} ${unit}${n === 1 ? "" : "s"} ago`;
  if (diff < MINUTE) return "just now";
  if (diff < HOUR) return plural(Math.floor(diff / MINUTE), "minute");
  if (diff < DAY) return plural(Math.floor(diff / HOUR), "hour");
  if (diff < 7 * DAY) return plural(Math.floor(diff / DAY), "day");
  return `on ${new Date(at).toLocaleDateString([], { month: "long", day: "numeric", year: "numeric" })}`;
}

/** Full date for detail fields, such as "Dec 3, 2026". */
export function longDate(iso: string | null | undefined) {
  if (!iso) return "";
  const at = Date.parse(iso);
  if (!Number.isFinite(at)) return "";
  return new Date(at).toLocaleDateString([], {
    month: "short",
    day: "numeric",
    year: "numeric",
  });
}

/** True when the time is within the window, for "active now" cues. */
export function isRecent(
  iso: string | null | undefined,
  windowMs: number,
  now = Date.now(),
) {
  if (!iso) return false;
  const at = Date.parse(iso);
  return Number.isFinite(at) && now - at < windowMs;
}

export type RepositoryLabel = { host: string; path: string };

/**
 * Splits an HTTPS remote into its host and "owner/name" path, without the
 * .git suffix. Returns null for an empty or unreadable URL.
 */
export function repositoryLabel(raw: string): RepositoryLabel | null {
  if (!raw) return null;
  try {
    const url = new URL(raw);
    const path = url.pathname.replace(/^\/+|\/+$/g, "").replace(/\.git$/, "");
    if (!path) return null;
    return { host: url.host.replace(/^www\./, ""), path };
  } catch {
    return null;
  }
}

/**
 * Short display name for a repository remote: "owner/name" on GitHub,
 * "host/owner/name" elsewhere. Returns null for an empty or unreadable URL.
 */
export function repositoryName(raw: string): string | null {
  const label = repositoryLabel(raw);
  if (!label) return null;
  return label.host === "github.com"
    ? label.path
    : `${label.host}/${label.path}`;
}

/** Web page for a repository remote, for opening in the browser. */
export function repositoryWebUrl(raw: string): string | null {
  const label = repositoryLabel(raw);
  return label ? `https://${label.host}/${label.path}` : null;
}

/**
 * Day group for a history list, as in mail and chat apps: "Today",
 * "Yesterday", "Previous 7 days", "Previous 30 days", then the month.
 */
export function dateGroup(iso: string, now = Date.now()): string {
  const at = Date.parse(iso);
  if (!Number.isFinite(at)) return "Earlier";
  const startOfToday = new Date(now);
  startOfToday.setHours(0, 0, 0, 0);
  const days = Math.floor((startOfToday.getTime() - at) / DAY) + 1;
  if (at >= startOfToday.getTime()) return "Today";
  if (days <= 1) return "Yesterday";
  if (days <= 7) return "Previous 7 days";
  if (days <= 30) return "Previous 30 days";
  const date = new Date(at);
  const sameYear = date.getFullYear() === startOfToday.getFullYear();
  return date.toLocaleDateString([], {
    month: "long",
    year: sameYear ? undefined : "numeric",
  });
}
