import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";
export function gitEndpoints(
  raw: MobiusApiClient["raw"],
): MobiusApiClient["git"] {
  return {
    async sources(options) {
      const { data, error, response } = await raw.GET("/api/v1/git/sources", {
        signal: options?.signal,
      });
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async setDefault(provider) {
      const { error, response } = await raw.PUT("/api/v1/git/default", {
        body: { provider },
      });
      if (!response.ok) {
        throw apiErrorFromResponse(response, error);
      }
    },
  };
}
