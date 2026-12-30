import axios, {
  AxiosHeaders,
  isAxiosError,
  type AxiosInstance,
  type InternalAxiosRequestConfig,
} from "axios";
import {
  createAccountEndpoints,
  type AccountEndpoints,
} from "./endpoints/account.js";
import {
  createAgentCredentialsEndpoints,
  type AgentCredentialsEndpoints,
} from "./endpoints/agent-credentials.js";
import { createAuthEndpoints, type AuthEndpoints } from "./endpoints/auth.js";
import {
  createConnectionsEndpoints,
  type ConnectionsEndpoints,
} from "./endpoints/connections.js";
import {
  createDevicesEndpoints,
  type DevicesEndpoints,
} from "./endpoints/devices.js";
import { createGitEndpoints, type GitEndpoints } from "./endpoints/git.js";
import {
  createHarnessEndpoints,
  type HarnessEndpoints,
} from "./endpoints/harness.js";
import {
  createHarnessesEndpoints,
  type HarnessesEndpoints,
} from "./endpoints/harnesses.js";
import {
  createLLMProfilesEndpoints,
  type LLMProfilesEndpoints,
} from "./endpoints/llm-profiles.js";
import {
  createMonitoringEndpoints,
  type MonitoringEndpoints,
} from "./endpoints/monitoring.js";
import {
  createOnboardingEndpoints,
  type OnboardingEndpoints,
} from "./endpoints/onboarding.js";
import {
  createProjectsEndpoints,
  type ProjectsEndpoints,
} from "./endpoints/projects.js";
import {
  createSandboxImagesEndpoints,
  type SandboxImagesEndpoints,
} from "./endpoints/sandbox-images.js";
import {
  createSessionsEndpoints,
  type SessionsEndpoints,
} from "./endpoints/sessions.js";
import {
  createSystemEndpoints,
  type SystemEndpoints,
} from "./endpoints/system.js";
import {
  createTasksEndpoints,
  type TasksEndpoints,
} from "./endpoints/tasks.js";
import { normalizeApiError } from "./errors.js";
import type { AuthTokens, TokenPair } from "./types.js";

const DEFAULT_TIMEOUT_MS = 10_000;
const REFRESH_PATH = "/api/v1/auth/refresh";
const PUBLIC_AUTH_PATHS = new Set([
  "/api/v1/onboarding/status",
  "/api/v1/onboarding",
  "/api/v1/auth/signin",
  "/api/v1/auth/pair",
  "/api/v1/auth/recovery/verify",
  "/api/v1/auth/recovery/reset",
  REFRESH_PATH,
]);

type RetryableConfig = InternalAxiosRequestConfig & {
  _retried?: boolean;
};

export interface MobiusApiClientConfig {
  /** Base origin (e.g. "https://mobius.example.com" on mobile, or "" for same-origin web). */
  baseUrl?: string;
  /** Optional initial token pair. */
  initialTokens?: AuthTokens | null;
  /** Optional pull-based token provider (e.g. reading from Zustand store). */
  getTokens?: () => AuthTokens | null;
  /**
   * Serializes refreshes with other clients that share the same tokens, such as
   * browser tabs. It must make their latest tokens visible to getTokens before
   * it runs the refresh, because reusing a rotated token revokes the session.
   */
  withRefreshLock?: <T>(refresh: () => Promise<T>) => Promise<T>;
  /** Invoked whenever single-flight token rotation succeeds. */
  onTokensRefreshed?: (tokens: AuthTokens) => Promise<void> | void;
  /** Invoked when refresh fails with 401/403 (session revoked/expired). */
  onSessionRevoked?: () => Promise<void> | void;
  /** Extra headers attached to every request (e.g. X-Client-Platform, X-Client-Version). */
  clientHeaders?: Record<string, string>;
  /** Include cookies on cross-origin/same-origin requests (useful on web). */
  withCredentials?: boolean;
  /** Default request timeout in milliseconds (defaults to 10_000). */
  timeoutMs?: number;
}

export interface MobiusApiClient {
  /** Underlying Axios instance with auth, refresh, and ApiError interceptors. */
  readonly http: AxiosInstance;
  /** Normalized base URL without trailing slash. */
  readonly baseUrl: string;
  /** Updates the in-memory token pair (when not using external getTokens). */
  setTokens: (tokens: AuthTokens | null) => void;
  /** Returns the current access token, optionally forcing a single-flight refresh. */
  getAccessToken: (forceRefresh?: boolean) => Promise<string | null>;

  readonly auth: AuthEndpoints;
  readonly onboarding: OnboardingEndpoints;
  readonly devices: DevicesEndpoints;
  readonly connections: ConnectionsEndpoints;
  readonly harnesses: HarnessesEndpoints;
  readonly system: SystemEndpoints;
  readonly account: AccountEndpoints;
  readonly monitoring: MonitoringEndpoints;
  readonly git: GitEndpoints;
  readonly agentCredentials: AgentCredentialsEndpoints;
  readonly llmProfiles: LLMProfilesEndpoints;
  readonly harness: HarnessEndpoints;
  readonly sandboxImages: SandboxImagesEndpoints;
  readonly projects: ProjectsEndpoints;
  readonly sessions: SessionsEndpoints;
  readonly tasks: TasksEndpoints;
}

/**
 * Creates a cross-platform (browser + React Native) Axios API client for the
 * Mobius REST API with OpenAPI-typed endpoint modules, single-flight rotating
 * JWT refresh, and uniform RFC 9457 ApiError normalization.
 */
export function createMobiusApiClient(
  config: MobiusApiClientConfig = {},
): MobiusApiClient {
  const baseUrl = (config.baseUrl ?? "").replace(/\/+$/, "");
  const timeoutMs = config.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  const staticHeaders: Record<string, string> = {
    Accept: "application/json",
    ...config.clientHeaders,
  };

  let memoryTokens: AuthTokens | null = config.initialTokens ?? null;
  let inflightRefresh: Promise<AuthTokens | null> | null = null;

  function readTokens(): AuthTokens | null {
    return config.getTokens ? config.getTokens() : memoryTokens;
  }

  function writeTokens(next: AuthTokens | null) {
    memoryTokens = next;
  }

  function refreshTokensOnce(
    failedAccessToken: string,
  ): Promise<AuthTokens | null> {
    return config.withRefreshLock
      ? config.withRefreshLock(() => rotateTokens(failedAccessToken))
      : rotateTokens(failedAccessToken);
  }

  async function rotateTokens(
    failedAccessToken: string,
  ): Promise<AuthTokens | null> {
    const current = readTokens();
    if (!current?.refreshToken) {
      writeTokens(null);
      await config.onSessionRevoked?.();
      return null;
    }

    // Another in-flight request already rotated the token pair.
    if (current.accessToken && current.accessToken !== failedAccessToken) {
      return current;
    }

    if (!inflightRefresh) {
      inflightRefresh = (async () => {
        try {
          const res = await axios.post<TokenPair>(
            REFRESH_PATH,
            { refresh_token: current.refreshToken },
            {
              baseURL: baseUrl,
              timeout: timeoutMs,
              withCredentials: config.withCredentials,
              headers: {
                ...staticHeaders,
                "Content-Type": "application/json",
              },
            },
          );
          if (!res.data.access_token || !res.data.refresh_token) {
            writeTokens(null);
            await config.onSessionRevoked?.();
            return null;
          }
          const next: AuthTokens = {
            accessToken: res.data.access_token,
            refreshToken: res.data.refresh_token,
          };
          writeTokens(next);
          await config.onTokensRefreshed?.(next);
          return next;
        } catch (error) {
          if (
            isAxiosError(error) &&
            (error.response?.status === 401 || error.response?.status === 403)
          ) {
            writeTokens(null);
            await config.onSessionRevoked?.();
          }
          return null;
        } finally {
          inflightRefresh = null;
        }
      })();
    }

    return inflightRefresh;
  }

  const http = axios.create({
    baseURL: baseUrl,
    timeout: timeoutMs,
    withCredentials: config.withCredentials,
    headers: staticHeaders,
  });

  http.interceptors.request.use((req) => {
    const tokens = readTokens();
    const headers = AxiosHeaders.from(req.headers);
    const requestUrl = req.url ?? "";
    if (
      tokens?.accessToken &&
      !headers.has("Authorization") &&
      !PUBLIC_AUTH_PATHS.has(requestUrl)
    ) {
      headers.set("Authorization", `Bearer ${tokens.accessToken}`);
    }
    req.headers = headers;
    return req;
  });

  http.interceptors.response.use(
    (response) => response,
    async (error: unknown) => {
      if (isAxiosError(error) && error.config) {
        const req = error.config as RetryableConfig;
        const status = error.response?.status;
        const requestUrl = req.url ?? "";

        if (
          status === 401 &&
          !req._retried &&
          !PUBLIC_AUTH_PATHS.has(requestUrl)
        ) {
          const authHeader = AxiosHeaders.from(req.headers).get(
            "Authorization",
          );
          const failedToken =
            typeof authHeader === "string" && authHeader.startsWith("Bearer ")
              ? authHeader.slice(7)
              : (readTokens()?.accessToken ?? "");

          if (failedToken) {
            req._retried = true;
            const refreshed = await refreshTokensOnce(failedToken);
            if (refreshed) {
              const headers = AxiosHeaders.from(req.headers);
              headers.set("Authorization", `Bearer ${refreshed.accessToken}`);
              req.headers = headers;
              return http(req);
            }
          }
        }
      }

      return Promise.reject(normalizeApiError(error));
    },
  );

  return {
    http,
    baseUrl,
    setTokens(tokens) {
      writeTokens(tokens);
    },
    async getAccessToken(forceRefresh = false) {
      const current = readTokens();
      if (!current) return null;
      if (!forceRefresh) return current.accessToken;
      const refreshed = await refreshTokensOnce(current.accessToken);
      return refreshed?.accessToken ?? null;
    },
    auth: createAuthEndpoints(http),
    onboarding: createOnboardingEndpoints(http),
    devices: createDevicesEndpoints(http),
    connections: createConnectionsEndpoints(http),
    harnesses: createHarnessesEndpoints(http),
    system: createSystemEndpoints(http),
    account: createAccountEndpoints(http),
    monitoring: createMonitoringEndpoints(http),
    git: createGitEndpoints(http),
    agentCredentials: createAgentCredentialsEndpoints(http),
    llmProfiles: createLLMProfilesEndpoints(http),
    harness: createHarnessEndpoints(http),
    sandboxImages: createSandboxImagesEndpoints(http),
    projects: createProjectsEndpoints(http),
    sessions: createSessionsEndpoints(http, baseUrl),
    tasks: createTasksEndpoints(http),
  };
}
