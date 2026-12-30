import type { AxiosInstance } from "axios";
import type {
  AgentCredential,
  AgentCredentialList,
  RequestOptions,
  SaveAgentCredentialInput,
} from "../types.js";

export interface AgentCredentialsEndpoints {
  list: (options?: RequestOptions) => Promise<AgentCredential[]>;
  save: (
    id: string,
    body: SaveAgentCredentialInput,
  ) => Promise<AgentCredential>;
  delete: (id: string) => Promise<void>;
}

export function createAgentCredentialsEndpoints(
  http: AxiosInstance,
): AgentCredentialsEndpoints {
  return {
    async list(options) {
      const { data } = await http.get<AgentCredentialList>(
        "/api/v1/agent-credentials",
        { signal: options?.signal },
      );
      return data.credentials;
    },
    async save(id, body) {
      const { data } = await http.put<AgentCredential>(
        `/api/v1/agent-credentials/${encodeURIComponent(id)}`,
        body,
      );
      return data;
    },
    async delete(id) {
      await http.delete(`/api/v1/agent-credentials/${encodeURIComponent(id)}`);
    },
  };
}
