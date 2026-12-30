import type { AxiosInstance } from "axios";
import type { EventPage, RequestOptions, SystemStatus } from "../types.js";

export interface SystemEndpoints {
  getStatus: (options?: RequestOptions) => Promise<SystemStatus>;
  listEvents: (params?: {
    streamId?: string;
    after?: number;
    limit?: number;
    signal?: AbortSignal;
  }) => Promise<EventPage>;
}

export function createSystemEndpoints(http: AxiosInstance): SystemEndpoints {
  return {
    async getStatus(options) {
      const { data } = await http.get<SystemStatus>("/api/v1/system/status", {
        signal: options?.signal,
      });
      return data;
    },
    async listEvents(params) {
      const { data } = await http.get<EventPage>("/api/v1/system/events", {
        params: {
          stream_id: params?.streamId,
          after: params?.after,
          limit: params?.limit,
        },
        signal: params?.signal,
      });
      return data;
    },
  };
}
