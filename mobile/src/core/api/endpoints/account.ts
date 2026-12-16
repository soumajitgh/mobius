import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";
export function accountEndpoints(
  raw: MobiusApiClient["raw"],
): MobiusApiClient["account"] {
  return {
    async get(options) {
      const { data, error, response } = await raw.GET("/api/v1/auth/me", {
        signal: options?.signal,
      });
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async update(body) {
      const { error, response } = await raw.PATCH("/api/v1/auth/me", {
        body,
      });
      if (!response.ok) {
        throw apiErrorFromResponse(response, error);
      }
    },
  };
}
