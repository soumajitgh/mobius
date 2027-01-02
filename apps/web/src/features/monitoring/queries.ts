import type { MonitoringRange, MonitoringSeries } from "@mobius/api";
import { queryOptions } from "@tanstack/react-query";
import { api } from "@/lib/api-client";

export const monitoringKeys = {
  all: ["monitoring"] as const,
  summary: () => [...monitoringKeys.all, "summary"] as const,
  series: (range: MonitoringRange) =>
    [...monitoringKeys.all, "series", range] as const,
};

export function monitoringSummaryQueryOptions() {
  return queryOptions({
    queryKey: monitoringKeys.summary(),
    queryFn: ({ signal }) => api.monitoring.getSummary({ signal }),
    staleTime: 3_000,
    refetchInterval: 5_000,
    refetchIntervalInBackground: false,
  });
}

export function monitoringSeriesQueryOptions(
  range: MonitoringRange,
  enabled: boolean = true,
) {
  return queryOptions({
    queryKey: monitoringKeys.series(range),
    queryFn: ({ signal }) =>
      api.monitoring.getSeries({ range, max_points: 240, signal }),
    enabled,
    staleTime: 2_000,
    refetchInterval: (query) => {
      const data = query.state.data as MonitoringSeries | undefined;
      if (data?.poll_ms && data.poll_ms > 0) {
        return Math.max(2_000, data.poll_ms);
      }
      return range === "15m" ? 5_000 : 15_000;
    },
    refetchIntervalInBackground: false,
  });
}
