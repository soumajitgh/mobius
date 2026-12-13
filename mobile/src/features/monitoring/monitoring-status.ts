import type { MonitoringSummary } from "./use-monitoring";

export function monitoringStatus(
  summary: MonitoringSummary | undefined,
  online: boolean,
  failed: boolean,
  paused: boolean,
) {
  if (!online) return "Offline";
  if (failed) return summary ? "Last known data" : "Connection failed";
  if (!summary) return "Connecting";
  if (!summary.server.ready) return "Unavailable";
  if (!summary.available) return "Metrics disabled";
  if (paused) return "Paused";
  if (!summary.sampled) return "Waiting for samples";
  return "Live";
}
