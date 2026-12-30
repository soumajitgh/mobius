import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";

export function agentCredentialsEndpoints(
  raw: MobiusApiClient["raw"],
): MobiusApiClient["agentCredentials"] {
  return {
    async list(options) {
      const { data, error, response } = await raw.GET(
        "/api/v1/agent-credentials",
        { signal: options?.signal },
      );
      if (error !== undefined || !data) {
        throw apiErrorFromResponse(response, error);
      }
      return data.credentials;
    },
  };
}
