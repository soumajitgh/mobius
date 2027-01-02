import type { Client } from "openapi-fetch";
import { unwrapData } from "../http.js";
import type {
  MonitoringSeries,
  MonitoringSeriesQuery,
  MonitoringSummary,
  paths,
  RequestOptions,
} from "../types.js";

export type MonitoringSummaryOptions = RequestOptions & {
  /** Skip the client-side ETag cache and force a fresh fetch. */
  bypassCache?: boolean;
};

export type MonitoringEndpoints = {
  getSummary: (
    options?: MonitoringSummaryOptions,
  ) => Promise<MonitoringSummary>;
  getSeries: (
    params?: MonitoringSeriesQuery & RequestOptions,
  ) => Promise<MonitoringSeries>;
};

export function createMonitoringEndpoints(
  raw: Client<paths>,
): MonitoringEndpoints {
  return {
    async getSummary(options) {
      return unwrapData(
        await raw.GET("/api/v1/monitoring/summary", {
          headers: options?.bypassCache
            ? { "X-Mobius-Bypass-Cache": "1" }
            : undefined,
          signal: options?.signal,
        }),
      );
    },
    async getSeries(params) {
      return unwrapData(
        await raw.GET("/api/v1/monitoring/series", {
          params: params
            ? {
                query: {
                  range: params.range,
                  from: params.from,
                  to: params.to,
                  max_points: params.max_points,
                },
              }
            : undefined,
          signal: params?.signal,
        }),
      );
    },
  };
}
