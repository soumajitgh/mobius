import type { Client } from "openapi-fetch";
import { unwrapData } from "../http.js";
import type {
  Account,
  AccountPreferences,
  OnboardingState,
  paths,
  RequestOptions,
  UpdateAccountInput,
  UpdateAccountPreferencesInput,
} from "../types.js";

export type AccountEndpoints = {
  get: (options?: RequestOptions) => Promise<Account>;
  update: (
    body: UpdateAccountInput,
    options?: RequestOptions,
  ) => Promise<Account>;
  getPreferences: (options?: RequestOptions) => Promise<AccountPreferences>;
  updatePreferences: (
    body: UpdateAccountPreferencesInput,
    options?: RequestOptions,
  ) => Promise<AccountPreferences>;
  getOnboarding: (options?: RequestOptions) => Promise<OnboardingState>;
  completeOnboarding: (options?: RequestOptions) => Promise<OnboardingState>;
};

export function createAccountEndpoints(raw: Client<paths>): AccountEndpoints {
  return {
    async get(options) {
      return unwrapData(
        await raw.GET("/api/v1/account", { signal: options?.signal }),
      );
    },
    async update(body, options) {
      return unwrapData(
        await raw.PATCH("/api/v1/account", { body, signal: options?.signal }),
      );
    },
    async getPreferences(options) {
      return unwrapData(
        await raw.GET("/api/v1/account/preferences", {
          signal: options?.signal,
        }),
      );
    },
    async updatePreferences(body, options) {
      return unwrapData(
        await raw.PATCH("/api/v1/account/preferences", {
          body,
          signal: options?.signal,
        }),
      );
    },
    async getOnboarding(options) {
      return unwrapData(
        await raw.GET("/api/v1/account/onboarding", {
          signal: options?.signal,
        }),
      );
    },
    async completeOnboarding(options) {
      return unwrapData(
        await raw.POST("/api/v1/account/onboarding/complete", {
          signal: options?.signal,
        }),
      );
    },
  };
}
