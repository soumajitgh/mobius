import type { Client } from "openapi-fetch";
import { unwrapData } from "../http.js";
import type {
  EventPage,
  Health,
  paths,
  RequestOptions,
  SystemEventsQuery,
  SystemStatus,
} from "../types.js";

export type SystemEndpoints = {
  getStatus: (options?: RequestOptions) => Promise<SystemStatus>;
  listEvents: (
    params?: SystemEventsQuery & RequestOptions,
  ) => Promise<EventPage>;
  getHealth: (options?: RequestOptions) => Promise<Health>;
  getReadiness: (options?: RequestOptions) => Promise<SystemStatus>;
};

export function createSystemEndpoints(raw: Client<paths>): SystemEndpoints {
  return {
    async getStatus(options) {
      return unwrapData(
        await raw.GET("/api/v1/system/status", { signal: options?.signal }),
      );
    },
    async listEvents(params) {
      return unwrapData(
        await raw.GET("/api/v1/system/events", {
          params: params
            ? {
                query: {
                  stream_id: params.stream_id,
                  after: params.after,
                  limit: params.limit,
                },
              }
            : undefined,
          signal: params?.signal,
        }),
      );
    },
    async getHealth(options) {
      return unwrapData(await raw.GET("/healthz", { signal: options?.signal }));
    },
    async getReadiness(options) {
      return unwrapData(await raw.GET("/readyz", { signal: options?.signal }));
    },
  };
}
