import type { AxiosInstance } from "axios";
import type {
  CreateLLMConnectionInput,
  GitConnection,
  GitConnectionList,
  LLMAuthSession,
  LLMConnection,
  LLMConnectionList,
  RequestOptions,
  StartLLMAuthSessionInput,
  UpdateGitConnectionInput,
  UpdateLLMConnectionInput,
  UpsertGitConnectionInput,
} from "../types.js";

const LONG_TIMEOUT_MS = 30_000;

export interface GitConnectionsEndpoints {
  list: (options?: RequestOptions) => Promise<GitConnectionList>;
  upsert: (
    provider: string,
    body: UpsertGitConnectionInput,
  ) => Promise<GitConnection>;
  update: (
    provider: string,
    body: UpdateGitConnectionInput,
  ) => Promise<GitConnection>;
  disconnect: (provider: string) => Promise<void>;
}

export interface LLMConnectionsEndpoints {
  list: (options?: RequestOptions) => Promise<LLMConnectionList>;
  create: (
    provider: string,
    body: CreateLLMConnectionInput,
  ) => Promise<LLMConnection>;
  update: (
    provider: string,
    connectionId: string,
    body: UpdateLLMConnectionInput,
  ) => Promise<LLMConnection>;
  delete: (provider: string, connectionId: string) => Promise<void>;
  signOut: (provider: string, connectionId: string) => Promise<void>;
  startAuthSession: (
    provider: string,
    body?: StartLLMAuthSessionInput,
  ) => Promise<LLMAuthSession>;
  getAuthSession: (
    provider: string,
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<LLMAuthSession>;
  submitAuthCode: (
    provider: string,
    sessionId: string,
    code: string,
  ) => Promise<LLMAuthSession>;
  cancelAuthSession: (provider: string, sessionId: string) => Promise<void>;
}

export interface ConnectionsEndpoints {
  readonly git: GitConnectionsEndpoints;
  readonly llm: LLMConnectionsEndpoints;
}

export function createConnectionsEndpoints(
  http: AxiosInstance,
): ConnectionsEndpoints {
  return {
    git: {
      async list(options) {
        const { data } = await http.get<GitConnectionList>(
          "/api/v1/connections/git",
          { signal: options?.signal },
        );
        return data;
      },
      async upsert(provider, body) {
        const { data } = await http.put<GitConnection>(
          `/api/v1/connections/git/${encodeURIComponent(provider)}`,
          body,
          { timeout: LONG_TIMEOUT_MS },
        );
        return data;
      },
      async update(provider, body) {
        const { data } = await http.patch<GitConnection>(
          `/api/v1/connections/git/${encodeURIComponent(provider)}`,
          body,
        );
        return data;
      },
      async disconnect(provider) {
        await http.delete(
          `/api/v1/connections/git/${encodeURIComponent(provider)}`,
        );
      },
    },
    llm: {
      async list(options) {
        const { data } = await http.get<LLMConnectionList>(
          "/api/v1/connections/llm",
          { signal: options?.signal },
        );
        return data;
      },
      async create(provider, body) {
        const { data } = await http.post<LLMConnection>(
          `/api/v1/connections/llm/${encodeURIComponent(provider)}`,
          body,
          { timeout: LONG_TIMEOUT_MS },
        );
        return data;
      },
      async update(provider, connectionId, body) {
        const { data } = await http.put<LLMConnection>(
          `/api/v1/connections/llm/${encodeURIComponent(provider)}/${encodeURIComponent(connectionId)}`,
          body,
          { timeout: LONG_TIMEOUT_MS },
        );
        return data;
      },
      async delete(provider, connectionId) {
        await http.delete(
          `/api/v1/connections/llm/${encodeURIComponent(provider)}/${encodeURIComponent(connectionId)}`,
        );
      },
      async signOut(provider, connectionId) {
        await http.post(
          `/api/v1/connections/llm/${encodeURIComponent(provider)}/${encodeURIComponent(connectionId)}/signout`,
          undefined,
          { timeout: LONG_TIMEOUT_MS },
        );
      },
      async startAuthSession(provider, body) {
        const { data } = await http.post<LLMAuthSession>(
          `/api/v1/connections/llm/${encodeURIComponent(provider)}/auth-sessions`,
          body ?? {},
        );
        return data;
      },
      async getAuthSession(provider, sessionId, options) {
        const { data } = await http.get<LLMAuthSession>(
          `/api/v1/connections/llm/${encodeURIComponent(provider)}/auth-sessions/${encodeURIComponent(sessionId)}`,
          { signal: options?.signal },
        );
        return data;
      },
      async submitAuthCode(provider, sessionId, code) {
        const { data } = await http.post<LLMAuthSession>(
          `/api/v1/connections/llm/${encodeURIComponent(provider)}/auth-sessions/${encodeURIComponent(sessionId)}/code`,
          { code },
        );
        return data;
      },
      async cancelAuthSession(provider, sessionId) {
        await http.delete(
          `/api/v1/connections/llm/${encodeURIComponent(provider)}/auth-sessions/${encodeURIComponent(sessionId)}`,
        );
      },
    },
  };
}
