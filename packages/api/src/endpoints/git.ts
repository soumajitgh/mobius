import type { AxiosInstance } from "axios";
import type {
  GitRepositoryList,
  GitSourceList,
  RequestOptions,
} from "../types.js";

export interface GitEndpoints {
  sources: (options?: RequestOptions) => Promise<GitSourceList>;
  repositories: (
    provider: string,
    params?: RequestOptions & { query?: string; limit?: number },
  ) => Promise<GitRepositoryList>;
  setDefault: (provider: string) => Promise<void>;
}

export function createGitEndpoints(http: AxiosInstance): GitEndpoints {
  return {
    async sources(options) {
      const { data } = await http.get<GitSourceList>("/api/v1/git/sources", {
        signal: options?.signal,
      });
      return data;
    },
    async repositories(provider, params) {
      const { data } = await http.get<GitRepositoryList>(
        `/api/v1/git/sources/${encodeURIComponent(provider)}/repositories`,
        {
          params: {
            query: params?.query || undefined,
            limit: params?.limit,
          },
          signal: params?.signal,
        },
      );
      return data;
    },
    async setDefault(provider) {
      await http.patch("/api/v1/account/preferences", {
        default_git_provider: provider,
      });
    },
  };
}
