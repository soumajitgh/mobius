import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";
export function harnessEndpoints(
  raw: MobiusApiClient["raw"],
): MobiusApiClient["harness"] {
  return {
    async getDefault(options) {
      const { data, error, response } = await raw.GET(
        "/api/v1/harness/default",
        { signal: options?.signal },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data;
    },
    async setDefault(kind) {
      const { error, response } = await raw.PUT("/api/v1/harness/default", {
        body: { harness_kind: kind },
      });
      if (!response.ok) {
        throw apiErrorFromResponse(response, error);
      }
    },
  };
}
