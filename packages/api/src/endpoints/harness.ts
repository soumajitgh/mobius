import type { AxiosInstance } from "axios";
import type {
  AccountPreferences,
  RequestOptions,
  SessionHarness,
} from "../types.js";

export interface HarnessEndpoints {
  getDefault: (
    options?: RequestOptions,
  ) => Promise<{ harness: SessionHarness }>;
  setDefault: (kind: SessionHarness) => Promise<void>;
}

export function createHarnessEndpoints(http: AxiosInstance): HarnessEndpoints {
  return {
    async getDefault(options) {
      const { data } = await http.get<AccountPreferences>(
        "/api/v1/account/preferences",
        { signal: options?.signal },
      );
      return { harness: data.default_harness };
    },
    async setDefault(kind) {
      await http.patch("/api/v1/account/preferences", {
        default_harness: kind,
      });
    },
  };
}
