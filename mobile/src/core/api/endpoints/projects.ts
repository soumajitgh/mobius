import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";
export function projectsEndpoints(
  raw: MobiusApiClient["raw"],
): MobiusApiClient["projects"] {
  return {
    async list(params) {
      const { data, error, response } = await raw.GET("/api/v1/projects", {
        params: { query: { cursor: params?.cursor, limit: params?.limit } },
        signal: params?.signal,
      });
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async get(projectId, options) {
      const { data, error, response } = await raw.GET(
        "/api/v1/projects/{projectId}",
        {
          params: { path: { projectId } },
          signal: options?.signal,
        },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async update(projectId, body) {
      const { data, error, response } = await raw.PATCH(
        "/api/v1/projects/{projectId}",
        { params: { path: { projectId } }, body },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async listSessions(projectId, params) {
      const { data, error, response } = await raw.GET(
        "/api/v1/projects/{projectId}/sessions",
        {
          params: {
            path: { projectId },
            query: {
              cursor: params?.cursor,
              limit: params?.limit,
              query: params?.query || undefined,
              sort: params?.sort,
              filter: params?.filter,
            },
          },
          signal: params?.signal,
        },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
  };
}
