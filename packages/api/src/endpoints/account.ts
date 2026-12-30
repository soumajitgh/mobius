import type { AxiosInstance } from "axios";
import type {
  Account,
  AccountPreferences,
  RequestOptions,
  UpdateAccountInput,
  UpdateAccountPreferencesInput,
} from "../types.js";

export interface AccountEndpoints {
  get: (
    options?: RequestOptions & { deviceModel?: string },
  ) => Promise<Account>;
  update: (body: UpdateAccountInput) => Promise<Account>;
  getPreferences: (options?: RequestOptions) => Promise<AccountPreferences>;
  updatePreferences: (
    body: UpdateAccountPreferencesInput,
  ) => Promise<AccountPreferences>;
}

export function createAccountEndpoints(http: AxiosInstance): AccountEndpoints {
  return {
    async get(options) {
      const { data } = await http.get<Account>("/api/v1/account", {
        signal: options?.signal,
        headers: options?.deviceModel
          ? { "X-Mobius-Device-Model": encodeURIComponent(options.deviceModel) }
          : undefined,
      });
      return data;
    },
    async update(body) {
      const { data } = await http.patch<Account>("/api/v1/account", body);
      return data;
    },
    async getPreferences(options) {
      const { data } = await http.get<AccountPreferences>(
        "/api/v1/account/preferences",
        { signal: options?.signal },
      );
      return data;
    },
    async updatePreferences(body) {
      const { data } = await http.patch<AccountPreferences>(
        "/api/v1/account/preferences",
        body,
      );
      return data;
    },
  };
}
