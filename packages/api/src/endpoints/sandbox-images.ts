import type { AxiosInstance } from "axios";
import type { RequestOptions, SandboxImageList } from "../types.js";

export interface SandboxImagesEndpoints {
  list: (options?: RequestOptions) => Promise<SandboxImageList>;
}

export function createSandboxImagesEndpoints(
  http: AxiosInstance,
): SandboxImagesEndpoints {
  return {
    async list(options) {
      const { data } = await http.get<SandboxImageList>(
        "/api/v1/sandbox-images",
        { signal: options?.signal },
      );
      return data;
    },
  };
}
