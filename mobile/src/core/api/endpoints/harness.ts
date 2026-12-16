import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";

export function harnessEndpoints(
  raw: MobiusApiClient["raw"],
): MobiusApiClient["harness"] {
  return {
    async getDefault(options) {
      const { data, error, response } = await raw.GET(
        "/api/v1/account/preferences",
        { signal: options?.signal },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return { harness: data.default_harness };
    },
    async setDefault(kind) {
      const { error, response } = await raw.PATCH(
        "/api/v1/account/preferences",
        { body: { default_harness: kind } },
      );
      if (!response.ok) {
        throw apiErrorFromResponse(response, error);
      }
    },
  };
}
