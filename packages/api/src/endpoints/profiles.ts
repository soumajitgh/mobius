import type { Client } from "openapi-fetch";
import { assertOk, unwrapData } from "../http.js";
import type {
  CreateProfileInput,
  LLMProfile,
  LLMProfileList,
  paths,
  RequestOptions,
  UpdateLLMProfileInput,
} from "../types.js";

export type ProfilesEndpoints = {
  list: (options?: RequestOptions) => Promise<LLMProfileList>;
  create: (
    body: CreateProfileInput,
    options?: RequestOptions,
  ) => Promise<LLMProfile>;
  get: (profileId: string, options?: RequestOptions) => Promise<LLMProfile>;
  update: (
    profileId: string,
    body: UpdateLLMProfileInput,
    options?: RequestOptions,
  ) => Promise<LLMProfile>;
  delete: (profileId: string, options?: RequestOptions) => Promise<void>;
};

export function createProfilesEndpoints(raw: Client<paths>): ProfilesEndpoints {
  return {
    async list(options) {
      return unwrapData(
        await raw.GET("/api/v1/profiles", { signal: options?.signal }),
      );
    },
    async create(body, options) {
      return unwrapData(
        await raw.POST("/api/v1/profiles", { body, signal: options?.signal }),
      );
    },
    async get(profileId, options) {
      return unwrapData(
        await raw.GET("/api/v1/profiles/{profileId}", {
          params: { path: { profileId } },
          signal: options?.signal,
        }),
      );
    },
    async update(profileId, body, options) {
      return unwrapData(
        await raw.PATCH("/api/v1/profiles/{profileId}", {
          params: { path: { profileId } },
          body,
          signal: options?.signal,
        }),
      );
    },
    async delete(profileId, options) {
      assertOk(
        await raw.DELETE("/api/v1/profiles/{profileId}", {
          params: { path: { profileId } },
          signal: options?.signal,
        }),
      );
    },
  };
}
