import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";

export function llmProfilesEndpoints(
  raw: MobiusApiClient["raw"],
): MobiusApiClient["llmProfiles"] {
  return {
    async list(options) {
      const { data, error, response } = await raw.GET("/api/v1/llm-profiles", {
        signal: options?.signal,
      });
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async setStar(id, starred) {
      const { error, response } = await raw.PATCH(
        "/api/v1/llm-profiles/{profileId}",
        {
          params: { path: { profileId: id } },
          body: { starred },
        },
      );
      if (!response.ok) throw apiErrorFromResponse(response, error);
    },
    async setDefault(id) {
      const { error, response } = await raw.PATCH(
        "/api/v1/account/preferences",
        { body: { default_profile_id: id } },
      );
      if (!response.ok) {
        throw apiErrorFromResponse(response, error);
      }
    },
  };
}
