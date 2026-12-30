import type { AxiosInstance } from "axios";
import type {
  LLMProfile,
  LLMProfileList,
  RequestOptions,
  UpdateLLMProfileInput,
} from "../types.js";

export interface LLMProfilesEndpoints {
  list: (options?: RequestOptions) => Promise<LLMProfileList>;
  update: (
    profileId: string,
    body: UpdateLLMProfileInput,
  ) => Promise<LLMProfile>;
  setStar: (profileId: string, starred: boolean) => Promise<void>;
  setDefault: (profileId: string) => Promise<void>;
}

export function createLLMProfilesEndpoints(
  http: AxiosInstance,
): LLMProfilesEndpoints {
  return {
    async list(options) {
      const { data } = await http.get<LLMProfileList>("/api/v1/llm-profiles", {
        signal: options?.signal,
      });
      return data;
    },
    async update(profileId, body) {
      const { data } = await http.patch<LLMProfile>(
        `/api/v1/llm-profiles/${encodeURIComponent(profileId)}`,
        body,
      );
      return data;
    },
    async setStar(profileId, starred) {
      await http.patch(
        `/api/v1/llm-profiles/${encodeURIComponent(profileId)}`,
        { starred },
      );
    },
    async setDefault(profileId) {
      await http.patch("/api/v1/account/preferences", {
        default_profile_id: profileId,
      });
    },
  };
}
