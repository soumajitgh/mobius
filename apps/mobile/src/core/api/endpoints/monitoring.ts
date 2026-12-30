import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";
export function monitoringEndpoints(
  raw: MobiusApiClient["raw"],
): MobiusApiClient["monitoring"] {
  return {
    async getSummary(options) {
      const { data, error, response } = await raw.GET(
        "/api/v1/monitoring/summary",
        {
          signal: options?.signal,
          headers: options?.bypassCache
            ? { "X-Mobius-Bypass-Cache": "1" }
            : undefined,
        },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async getSeries(params) {
      const { data, error, response } = await raw.GET(
        "/api/v1/monitoring/series",
        {
          params: {
            query: {
              range: params.range,
              after: params.after,
              max_points: params.maxPoints,
            },
          },
          signal: params.signal,
        },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
  };
}
