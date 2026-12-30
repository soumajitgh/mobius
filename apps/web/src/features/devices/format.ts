import type { Device } from "@mobius/api";
import { formatRelativeTime } from "@/lib/format";

export function deviceKindLabel(kind: Device["kind"]): string {
  switch (kind) {
    case "mobile":
      return "Mobile";
    case "web":
      return "Web";
    case "api":
    default:
      return "API";
  }
}

export function deviceStatusLabel(status: Device["status"]): string {
  switch (status) {
    case "active":
      return "Active now";
    case "recent":
      return "Recently active";
    case "idle":
    default:
      return "Idle";
  }
}

export function formatDeviceLastSeen(device: Device): string {
  if (device.active_streams > 0) return "Live stream";
  const timeMs = Date.parse(device.last_seen_at);
  if (Number.isFinite(timeMs) && Date.now() - timeMs < 60_000) {
    return "Just now";
  }
  return formatRelativeTime(device.last_seen_at);
}
