import type { Client } from "openapi-fetch";
import { unwrapData } from "../http.js";
import type {
  HarnessList,
  HarnessStatus,
  HarnessUpdate,
  paths,
  RequestOptions,
  SessionHarness,
  UpdateHarnessSettingsInput,
} from "../types.js";

export type HarnessesEndpoints = {
  list: (options?: RequestOptions) => Promise<HarnessList>;
  get: (
    harnessId: SessionHarness,
    options?: RequestOptions,
  ) => Promise<HarnessStatus>;
  updateSettings: (
    harnessId: SessionHarness,
    body: UpdateHarnessSettingsInput,
    options?: RequestOptions,
  ) => Promise<HarnessStatus>;
  triggerUpdate: (
    harnessId: SessionHarness,
    options?: RequestOptions,
  ) => Promise<HarnessUpdate>;
  getUpdate: (
    harnessId: SessionHarness,
    updateId: string,
    options?: RequestOptions,
  ) => Promise<HarnessUpdate>;
  rollback: (
    harnessId: SessionHarness,
    options?: RequestOptions,
  ) => Promise<HarnessStatus>;
};

export function createHarnessesEndpoints(
  raw: Client<paths>,
): HarnessesEndpoints {
  return {
    async list(options) {
      return unwrapData(
        await raw.GET("/api/v1/harnesses", { signal: options?.signal }),
      );
    },
    async get(harnessId, options) {
      return unwrapData(
        await raw.GET("/api/v1/harnesses/{harnessId}", {
          params: { path: { harnessId } },
          signal: options?.signal,
        }),
      );
    },
    async updateSettings(harnessId, body, options) {
      return unwrapData(
        await raw.PATCH("/api/v1/harnesses/{harnessId}", {
          params: { path: { harnessId } },
          body,
          signal: options?.signal,
        }),
      );
    },
    async triggerUpdate(harnessId, options) {
      return unwrapData(
        await raw.POST("/api/v1/harnesses/{harnessId}/updates", {
          params: { path: { harnessId } },
          signal: options?.signal,
        }),
      );
    },
    async getUpdate(harnessId, updateId, options) {
      return unwrapData(
        await raw.GET("/api/v1/harnesses/{harnessId}/updates/{updateId}", {
          params: { path: { harnessId, updateId } },
          signal: options?.signal,
        }),
      );
    },
    async rollback(harnessId, options) {
      return unwrapData(
        await raw.POST("/api/v1/harnesses/{harnessId}/rollback", {
          params: { path: { harnessId } },
          signal: options?.signal,
        }),
      );
    },
  };
}
