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
      const { error, response } = await raw.PATCH(
        "/api/v1/account/preferences",
        { body: { default_git_provider: provider } },
      );
      if (!response.ok) {
        throw apiErrorFromResponse(response, error);
      }
    },
  };
}
