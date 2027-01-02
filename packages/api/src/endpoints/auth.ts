import type { Client } from "openapi-fetch";
import { apiErrorFromResponse } from "../errors.js";
import { assertOk, unwrapData } from "../http.js";
import type {
  Account,
  AuthSessionsQuery,
  ChangePasswordInput,
  Device,
  DeviceList,
  InstanceStatus,
  LoginInput,
  PairInput,
  PairingCodeInput,
  PairingCodeResponse,
  paths,
  RecoveryResetInput,
  RecoveryTicket,
  RecoveryVerifyInput,
  RequestOptions,
  SetupInput,
  TokenPair,
  UpdateCurrentAuthSessionInput,
} from "../types.js";

export type LoginOptions = RequestOptions & {
  clientPlatform?: string;
};

export type AuthEndpoints = {
  getSetupStatus: (options?: RequestOptions) => Promise<InstanceStatus>;
  setup: (body: SetupInput, options?: RequestOptions) => Promise<Account>;
  login: (body: LoginInput, options?: LoginOptions) => Promise<TokenPair>;
  logout: (options?: RequestOptions) => Promise<void>;
  refresh: (
    refreshToken: string,
    options?: RequestOptions,
  ) => Promise<TokenPair>;
  /** Development-only auto-pairing endpoint (`MOBIUS_SERVER_DEV_AUTOLINK=true`). */
  devAutolink: (options?: RequestOptions) => Promise<TokenPair>;
  changePassword: (
    body: ChangePasswordInput,
    options?: RequestOptions,
  ) => Promise<void>;
  verifyRecoveryToken: (
    body: RecoveryVerifyInput,
    options?: RequestOptions,
  ) => Promise<RecoveryTicket>;
  resetPassword: (
    body: RecoveryResetInput,
    options?: RequestOptions,
  ) => Promise<void>;
  issuePairingCode: (
    body?: PairingCodeInput,
    options?: RequestOptions,
  ) => Promise<PairingCodeResponse>;
  exchangePairingCode: (
    body: PairInput,
    options?: RequestOptions,
  ) => Promise<TokenPair>;
  listSessions: (
    params?: AuthSessionsQuery & RequestOptions,
  ) => Promise<DeviceList>;
  renameSession: (
    sessionId: string,
    name: string,
    options?: RequestOptions,
  ) => Promise<Device>;
  revokeSession: (sessionId: string, options?: RequestOptions) => Promise<void>;
  updateCurrentSession: (
    body: UpdateCurrentAuthSessionInput,
    options?: RequestOptions,
  ) => Promise<void>;
};

export function createAuthEndpoints(
  raw: Client<paths>,
  baseUrl: string,
  managedFetch: (request: Request) => Promise<Response>,
): AuthEndpoints {
  return {
    async getSetupStatus(options) {
      return unwrapData(
        await raw.GET("/api/v1/auth/setup", { signal: options?.signal }),
      );
    },
    async setup(body, options) {
      return unwrapData(
        await raw.POST("/api/v1/auth/setup", {
          body,
          signal: options?.signal,
        }),
      );
    },
    async login(body, options) {
      return unwrapData(
        await raw.POST("/api/v1/auth/login", {
          body,
          params: options?.clientPlatform
            ? { header: { "X-Client-Platform": options.clientPlatform } }
            : undefined,
          signal: options?.signal,
        }),
      );
    },
    async logout(options) {
      assertOk(
        await raw.POST("/api/v1/auth/logout", { signal: options?.signal }),
      );
    },
    async refresh(refreshToken, options) {
      return unwrapData(
        await raw.POST("/api/v1/auth/refresh", {
          body: { refresh_token: refreshToken },
          signal: options?.signal,
        }),
      );
    },
    async devAutolink(options) {
      const req = new Request(`${baseUrl}/api/v1/auth/dev-autolink`, {
        method: "POST",
        signal: options?.signal,
      });
      const response = await managedFetch(req);
      let body: unknown;
      try {
        body = await response.json();
      } catch {
        body = undefined;
      }
      if (!response.ok) {
        throw apiErrorFromResponse(response, body);
      }
      const envelope = body as { data?: TokenPair } | undefined;
      if (!envelope?.data?.access_token || !envelope.data.refresh_token) {
        throw apiErrorFromResponse(response, body);
      }
      return envelope.data;
    },
    async changePassword(body, options) {
      assertOk(
        await raw.PUT("/api/v1/auth/password", {
          body,
          signal: options?.signal,
        }),
      );
    },
    async verifyRecoveryToken(body, options) {
      return unwrapData(
        await raw.POST("/api/v1/auth/recovery/verify", {
          body,
          signal: options?.signal,
        }),
      );
    },
    async resetPassword(body, options) {
      assertOk(
        await raw.POST("/api/v1/auth/recovery/reset", {
          body,
          signal: options?.signal,
        }),
      );
    },
    async issuePairingCode(body, options) {
      return unwrapData(
        await raw.POST("/api/v1/auth/pairing/code", {
          body: body ?? {},
          signal: options?.signal,
        }),
      );
    },
    async exchangePairingCode(body, options) {
      return unwrapData(
        await raw.POST("/api/v1/auth/pairing/exchange", {
          body,
          signal: options?.signal,
        }),
      );
    },
    async listSessions(params) {
      return unwrapData(
        await raw.GET("/api/v1/auth/sessions", {
          params:
            params?.filter !== undefined
              ? { query: { filter: params.filter } }
              : undefined,
          signal: params?.signal,
        }),
      );
    },
    async renameSession(sessionId, name, options) {
      return unwrapData(
        await raw.PATCH("/api/v1/auth/sessions/{sessionId}", {
          params: { path: { sessionId } },
          body: { name },
          signal: options?.signal,
        }),
      );
    },
    async revokeSession(sessionId, options) {
      assertOk(
        await raw.DELETE("/api/v1/auth/sessions/{sessionId}", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async updateCurrentSession(body, options) {
      assertOk(
        await raw.PATCH("/api/v1/auth/sessions/current", {
          body,
          signal: options?.signal,
        }),
      );
    },
  };
}
