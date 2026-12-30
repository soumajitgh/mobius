import type { AxiosInstance } from "axios";
import type {
  HarnessList,
  HarnessStatus,
  RequestOptions,
  SessionHarness,
  UpdateHarnessSettingsInput,
} from "../types.js";

export interface HarnessesEndpoints {
  list: (options?: RequestOptions) => Promise<HarnessList>;
  updateSettings: (
    kind: SessionHarness,
    body: UpdateHarnessSettingsInput,
  ) => Promise<HarnessStatus>;
  triggerUpdate: (kind: SessionHarness) => Promise<HarnessStatus>;
  revert: (kind: SessionHarness) => Promise<HarnessStatus>;
}

export function createHarnessesEndpoints(
  http: AxiosInstance,
): HarnessesEndpoints {
  return {
    async list(options) {
      const { data } = await http.get<HarnessList>("/api/v1/harnesses", {
        signal: options?.signal,
      });
      return data;
    },
    async updateSettings(kind, body) {
      const { data } = await http.patch<HarnessStatus>(
        `/api/v1/harnesses/${encodeURIComponent(kind)}`,
        body,
      );
      return data;
    },
    async triggerUpdate(kind) {
      const { data } = await http.post<HarnessStatus>(
        `/api/v1/harnesses/${encodeURIComponent(kind)}/update`,
      );
      return data;
    },
    async revert(kind) {
      const { data } = await http.post<HarnessStatus>(
        `/api/v1/harnesses/${encodeURIComponent(kind)}/revert`,
      );
      return data;
    },
  };
}
