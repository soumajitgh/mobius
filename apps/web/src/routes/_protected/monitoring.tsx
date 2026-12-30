import type { MonitoringRange } from "@mobius/api";
import { createFileRoute } from "@tanstack/react-router";
import { MonitoringPage } from "@/features/monitoring";

const VALID_RANGES = new Set<MonitoringRange>(["15m", "1h", "6h", "24h", "7d"]);

export interface MonitoringSearch {
  range?: MonitoringRange;
}

export const Route = createFileRoute("/_protected/monitoring")({
  validateSearch: (search: Record<string, unknown>): MonitoringSearch => ({
    range:
      typeof search.range === "string" &&
      VALID_RANGES.has(search.range as MonitoringRange)
        ? (search.range as MonitoringRange)
        : undefined,
  }),
  component: MonitoringRouteComponent,
});

function MonitoringRouteComponent() {
  const { range } = Route.useSearch();
  return <MonitoringPage range={range ?? "15m"} />;
}
