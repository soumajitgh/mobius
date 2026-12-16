import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";

export function accountEndpoints(
  raw: MobiusApiClient["raw"],
): MobiusApiClient["account"] {
  return {
    async get(options) {
      const { data, error, response } = await raw.GET("/api/v1/account", {
        signal: options?.signal,
      });
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async update(body) {
      const { data, error, response } = await raw.PATCH("/api/v1/account", {
        body,
      });
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async getPreferences(options) {
      const { data, error, response } = await raw.GET(
        "/api/v1/account/preferences",
        { signal: options?.signal },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async updatePreferences(body) {
      const { data, error, response } = await raw.PATCH(
        "/api/v1/account/preferences",
        { body },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
  };
}
