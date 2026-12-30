import type { AxiosInstance } from "axios";
import type { OnboardingState, RequestOptions } from "../types.js";

export interface OnboardingEndpoints {
  getState: (options?: RequestOptions) => Promise<OnboardingState>;
  complete: () => Promise<OnboardingState>;
}

export function createOnboardingEndpoints(
  http: AxiosInstance,
): OnboardingEndpoints {
  return {
    async getState(options) {
      const { data } = await http.get<OnboardingState>(
        "/api/v1/onboarding/state",
        { signal: options?.signal },
      );
      return data;
    },
    async complete() {
      const { data } = await http.post<OnboardingState>(
        "/api/v1/onboarding/complete",
      );
      return data;
    },
  };
}
