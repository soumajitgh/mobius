import type { AxiosInstance } from "axios";
import type {
  MonitoringRange,
  MonitoringSeries,
  MonitoringSummary,
  RequestOptions,
} from "../types.js";

export interface MonitoringEndpoints {
  getSummary: (
    options?: RequestOptions & { bypassCache?: boolean },
  ) => Promise<MonitoringSummary>;
  getSeries: (params?: {
    range?: MonitoringRange;
    after?: number;
    maxPoints?: number;
    signal?: AbortSignal;
  }) => Promise<MonitoringSeries>;
}

export function createMonitoringEndpoints(
  http: AxiosInstance,
): MonitoringEndpoints {
  return {
    async getSummary(options) {
      const { data } = await http.get<MonitoringSummary>(
        "/api/v1/monitoring/summary",
        {
          signal: options?.signal,
          headers: options?.bypassCache
            ? { "X-Mobius-Bypass-Cache": "1" }
            : undefined,
        },
      );
      return data;
    },
    async getSeries(params) {
      const { data } = await http.get<MonitoringSeries>(
        "/api/v1/monitoring/series",
        {
          params: {
            range: params?.range,
            after: params?.after,
            max_points: params?.maxPoints,
          },
          signal: params?.signal,
        },
      );
      return data;
    },
  };
}
