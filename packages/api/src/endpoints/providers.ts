import type { Client } from "openapi-fetch";
import { assertOk, unwrapData } from "../http.js";
import type {
  CreateProviderConnectionInput,
  GitRepositoriesQuery,
  GitRepositoryList,
  LLMAuthSession,
  ModelList,
  paths,
  Provider,
  ProviderConnection,
  ProviderConnectionList,
  ProviderConnectionsQuery,
  ProviderList,
  ProvidersQuery,
  RequestOptions,
  StartLLMAuthSessionInput,
  UpdateProviderConnectionInput,
} from "../types.js";

export type ProvidersEndpoints = {
  list: (params?: ProvidersQuery & RequestOptions) => Promise<ProviderList>;
  get: (providerId: string, options?: RequestOptions) => Promise<Provider>;
  listConnections: (
    params?: ProviderConnectionsQuery & RequestOptions,
  ) => Promise<ProviderConnectionList>;
  listProviderConnections: (
    providerId: string,
    options?: RequestOptions,
  ) => Promise<ProviderConnectionList>;
  createConnection: (
    providerId: string,
    body: CreateProviderConnectionInput,
    options?: RequestOptions,
  ) => Promise<ProviderConnection>;
  getConnection: (
    providerId: string,
    connectionId: string,
    options?: RequestOptions,
  ) => Promise<ProviderConnection>;
  updateConnection: (
    providerId: string,
    connectionId: string,
    body: UpdateProviderConnectionInput,
    options?: RequestOptions,
  ) => Promise<ProviderConnection>;
  deleteConnection: (
    providerId: string,
    connectionId: string,
    options?: RequestOptions,
  ) => Promise<void>;
  signOutConnection: (
    providerId: string,
    connectionId: string,
    options?: RequestOptions,
  ) => Promise<ProviderConnection>;
  listConnectionModels: (
    providerId: string,
    connectionId: string,
    options?: RequestOptions,
  ) => Promise<ModelList>;
  listGitRepositories: (
    providerId: string,
    connectionId: string,
    params?: GitRepositoriesQuery & RequestOptions,
  ) => Promise<GitRepositoryList>;
  startAuthSession: (
    providerId: string,
    body?: StartLLMAuthSessionInput,
    options?: RequestOptions,
  ) => Promise<LLMAuthSession>;
  getAuthSession: (
    providerId: string,
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<LLMAuthSession>;
  submitAuthCode: (
    providerId: string,
    sessionId: string,
    code: string,
    options?: RequestOptions,
  ) => Promise<LLMAuthSession>;
  cancelAuthSession: (
    providerId: string,
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<void>;
};

export function createProvidersEndpoints(
  raw: Client<paths>,
): ProvidersEndpoints {
  return {
    async list(params) {
      return unwrapData(
        await raw.GET("/api/v1/providers", {
          params:
            params?.category !== undefined || params?.connected !== undefined
              ? {
                  query: {
                    category: params.category,
                    connected: params.connected,
                  },
                }
              : undefined,
          signal: params?.signal,
        }),
      );
    },
    async get(providerId, options) {
      return unwrapData(
        await raw.GET("/api/v1/providers/{providerId}", {
          params: { path: { providerId } },
          signal: options?.signal,
        }),
      );
    },
    async listConnections(params) {
      return unwrapData(
        await raw.GET("/api/v1/providers/connections", {
          params:
            params?.category !== undefined
              ? { query: { category: params.category } }
              : undefined,
          signal: params?.signal,
        }),
      );
    },
    async listProviderConnections(providerId, options) {
      return unwrapData(
        await raw.GET("/api/v1/providers/{providerId}/connections", {
          params: { path: { providerId } },
          signal: options?.signal,
        }),
      );
    },
    async createConnection(providerId, body, options) {
      return unwrapData(
        await raw.POST("/api/v1/providers/{providerId}/connections", {
          params: { path: { providerId } },
          body,
          signal: options?.signal,
        }),
      );
    },
    async getConnection(providerId, connectionId, options) {
      return unwrapData(
        await raw.GET(
          "/api/v1/providers/{providerId}/connections/{connectionId}",
          {
            params: { path: { providerId, connectionId } },
            signal: options?.signal,
          },
        ),
      );
    },
    async updateConnection(providerId, connectionId, body, options) {
      return unwrapData(
        await raw.PATCH(
          "/api/v1/providers/{providerId}/connections/{connectionId}",
          {
            params: { path: { providerId, connectionId } },
            body,
            signal: options?.signal,
          },
        ),
      );
    },
    async deleteConnection(providerId, connectionId, options) {
      assertOk(
        await raw.DELETE(
          "/api/v1/providers/{providerId}/connections/{connectionId}",
          {
            params: { path: { providerId, connectionId } },
            signal: options?.signal,
          },
        ),
      );
    },
    async signOutConnection(providerId, connectionId, options) {
      return unwrapData(
        await raw.POST(
          "/api/v1/providers/{providerId}/connections/{connectionId}/signout",
          {
            params: { path: { providerId, connectionId } },
            signal: options?.signal,
          },
        ),
      );
    },
    async listConnectionModels(providerId, connectionId, options) {
      return unwrapData(
        await raw.GET(
          "/api/v1/providers/{providerId}/connections/{connectionId}/models",
          {
            params: { path: { providerId, connectionId } },
            signal: options?.signal,
          },
        ),
      );
    },
    async listGitRepositories(providerId, connectionId, params) {
      return unwrapData(
        await raw.GET(
          "/api/v1/providers/{providerId}/connections/{connectionId}/repositories",
          {
            params: {
              path: { providerId, connectionId },
              query: {
                query: params?.query,
                limit: params?.limit,
              },
            },
            signal: params?.signal,
          },
        ),
      );
    },
    async startAuthSession(providerId, body, options) {
      return unwrapData(
        await raw.POST("/api/v1/providers/{providerId}/auth-sessions", {
          params: { path: { providerId } },
          body: body ?? {},
          signal: options?.signal,
        }),
      );
    },
    async getAuthSession(providerId, sessionId, options) {
      return unwrapData(
        await raw.GET(
          "/api/v1/providers/{providerId}/auth-sessions/{sessionId}",
          {
            params: { path: { providerId, sessionId } },
            signal: options?.signal,
          },
        ),
      );
    },
    async submitAuthCode(providerId, sessionId, code, options) {
      return unwrapData(
        await raw.POST(
          "/api/v1/providers/{providerId}/auth-sessions/{sessionId}/code",
          {
            params: { path: { providerId, sessionId } },
            body: { code },
            signal: options?.signal,
          },
        ),
      );
    },
    async cancelAuthSession(providerId, sessionId, options) {
      assertOk(
        await raw.DELETE(
          "/api/v1/providers/{providerId}/auth-sessions/{sessionId}",
          {
            params: { path: { providerId, sessionId } },
            signal: options?.signal,
          },
        ),
      );
    },
  };
}
