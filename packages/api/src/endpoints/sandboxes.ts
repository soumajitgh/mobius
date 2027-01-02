import type { Client } from "openapi-fetch";
import { unwrapData } from "../http.js";
import type { paths, RequestOptions, SandboxImageList } from "../types.js";

export type SandboxesEndpoints = {
  listImages: (options?: RequestOptions) => Promise<SandboxImageList>;
};

export function createSandboxesEndpoints(
  raw: Client<paths>,
): SandboxesEndpoints {
  return {
    async listImages(options) {
      return unwrapData(
        await raw.GET("/api/v1/sandboxes/images", { signal: options?.signal }),
      );
    },
  };
}
