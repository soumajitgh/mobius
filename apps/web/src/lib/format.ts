import type { SessionLifecycle } from "@mobius/api";

/**
 * Formats an ISO-8601 timestamp into the compact relative format used across
 * Mobius ("just now", "5m ago", "3h ago", "4d ago", "2mo ago", "1y ago").
 */
export function formatRelativeTime(
  value: string | Date | null | undefined,
  nowMs: number = Date.now(),
): string {
  if (!value) return "";
  const timeMs =
    value instanceof Date ? value.getTime() : Date.parse(String(value));
  if (!Number.isFinite(timeMs)) return "";

  const diffSec = Math.max(0, Math.floor((nowMs - timeMs) / 1000));
  if (diffSec < 60) return "just now";

  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m ago`;

  const diffHours = Math.floor(diffMin / 60);
  if (diffHours < 48) return `${diffHours}h ago`;

  const diffDays = Math.floor(diffHours / 24);
  if (diffDays < 60) return `${diffDays}d ago`;

  const diffMonths = Math.floor(diffDays / 30);
  if (diffDays < 730) return `${diffMonths}mo ago`;

  const diffYears = Math.floor(diffDays / 365);
  return `${diffYears}y ago`;
}

export function sessionStatusLabel(lifecycle: SessionLifecycle): string {
  switch (lifecycle) {
    case "starting":
      return "Sandbox starting";
    case "working":
      return "Agent working";
    case "live":
      return "Sandbox running";
    case "idle":
      return "Sandbox stopped";
    case "failed":
    default:
      return "Sandbox failed";
  }
}

export function prStateLabel(state: string | undefined): string {
  switch (state) {
    case "open":
      return "Open";
    case "draft":
      return "Draft";
    case "merged":
      return "Merged";
    case "closed":
      return "Closed";
    default:
      return state ?? "Pull request";
  }
}
