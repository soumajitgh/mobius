import type { Client } from "openapi-fetch";
import { unwrapData } from "../http.js";
import type { Model, ModelList, paths, RequestOptions } from "../types.js";

export type ModelsEndpoints = {
  list: (options?: RequestOptions) => Promise<ModelList>;
  get: (modelId: string, options?: RequestOptions) => Promise<Model>;
};

export function createModelsEndpoints(raw: Client<paths>): ModelsEndpoints {
  return {
    async list(options) {
      return unwrapData(
        await raw.GET("/api/v1/models", { signal: options?.signal }),
      );
    },
    async get(modelId, options) {
      return unwrapData(
        await raw.GET("/api/v1/models/{modelId}", {
          params: { path: { modelId } },
          signal: options?.signal,
        }),
      );
    },
  };
}
