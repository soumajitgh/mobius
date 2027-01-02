import createClient, { type Client } from "openapi-fetch";
import {
  createAccountEndpoints,
  type AccountEndpoints,
} from "./endpoints/account.js";
import { createAuthEndpoints, type AuthEndpoints } from "./endpoints/auth.js";
import {
  createHarnessesEndpoints,
  type HarnessesEndpoints,
} from "./endpoints/harnesses.js";
import {
  createModelsEndpoints,
  type ModelsEndpoints,
} from "./endpoints/models.js";
import {
  createMonitoringEndpoints,
  type MonitoringEndpoints,
} from "./endpoints/monitoring.js";
import {
  createProfilesEndpoints,
  type ProfilesEndpoints,
} from "./endpoints/profiles.js";
import {
  createProjectsEndpoints,
  type ProjectsEndpoints,
} from "./endpoints/projects.js";
import {
  createProvidersEndpoints,
  type ProvidersEndpoints,
} from "./endpoints/providers.js";
import {
  createSandboxesEndpoints,
  type SandboxesEndpoints,
} from "./endpoints/sandboxes.js";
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
import { extractPathname, fetchWithDeadline } from "./http.js";
import type { AuthTokens, paths, TokenPair } from "./types.js";

const DEFAULT_TIMEOUT_MS = 10_000;
const LONG_TIMEOUT_MS = 30_000;
const MAX_ETAG_ENTRIES = 64;
const REFRESH_PATH = "/api/v1/auth/refresh" satisfies keyof paths;

const PUBLIC_AUTH_PATHS = new Set<string>([
  "/api/v1/auth/setup",
  "/api/v1/auth/login",
  "/api/v1/auth/refresh",
  "/api/v1/auth/pairing/exchange",
  "/api/v1/auth/recovery/verify",
  "/api/v1/auth/recovery/reset",
  "/api/v1/auth/dev-autolink",
]);

const LONG_ROUTE_SUFFIXES = [
  "/workspace/changes",
  "/workspace/files",
  "/attachments",
  "/git/pull-request",
  "/git/pull-request/draft",
  "/git/pull-request/sync",
  "/git/push",
];

type CachedResponse = {
  etag: string;
  body: string;
  contentType: string;
};

export type MobiusApiClientConfig = {
  /**
   * API server origin without trailing slash (e.g. `"http://192.168.1.10:8080"`),
   * or `""` to use same-origin relative requests in the web app.
   */
  baseUrl?: string;
  /** Default headers sent on every request (e.g. `X-Client-Platform`, `X-Client-Version`). */
  clientHeaders?: Record<string, string>;
  /** Initial token pair (for clients managing tokens via `setTokens`). */
  initialTokens?: AuthTokens | null;
  /** Optional getter to read current tokens dynamically from an external store. */
  getTokens?: () => AuthTokens | null;
  /** Optional cross-tab / cross-client mutex around token refresh (e.g. Web Locks API). */
  withRefreshLock?: <T>(fn: () => Promise<T>) => Promise<T>;
  /** Called whenever a single-flight refresh rotates the token pair. */
  onTokensRefreshed?: (tokens: TokenPair) => Promise<void> | void;
  /** Called when refresh fails with 401/403 (session revoked or expired). */
  onSessionRevoked?: () => Promise<void> | void;
  /** Default request timeout in milliseconds (defaults to 10_000). */
  timeoutMs?: number;
  /** Forward cookies on cross-origin requests (web only). */
  withCredentials?: boolean;
  /** Optional custom `fetch` implementation (useful for testing). */
  fetch?: typeof fetch;
};

export type MobiusApiClient = {
  /** Strongly-typed `openapi-fetch` client for all OpenAPI-documented routes. */
  raw: Client<paths>;
  /** Configured server base URL without trailing slash (or `""` for same-origin). */
  baseUrl: string;
  /** Updates the in-memory token pair (used when `getTokens` is not provided). */
  setTokens: (tokens: AuthTokens | null) => void;
  /** Returns the current access token, optionally forcing a single-flight refresh. */
  getAccessToken: (forceRefresh?: boolean) => Promise<string | null>;
  /** Clears cached conditional-request ETags (e.g. on sign-out or pull-to-refresh). */
  clearCache: () => void;

  // Resource namespaces matching the Mobius v1 REST API
  auth: AuthEndpoints;
  account: AccountEndpoints;
  providers: ProvidersEndpoints;
  models: ModelsEndpoints;
  profiles: ProfilesEndpoints;
  harnesses: HarnessesEndpoints;
  sandboxes: SandboxesEndpoints;
  projects: ProjectsEndpoints;
  sessions: SessionsEndpoints;
  tasks: TasksEndpoints;
  monitoring: MonitoringEndpoints;
  system: SystemEndpoints;
};

function normalizeBaseUrl(raw?: string): string {
  return (raw ?? "").trim().replace(/\/+$/, "");
}

function isLongRoute(pathname: string): boolean {
  return LONG_ROUTE_SUFFIXES.some((suffix) => pathname.endsWith(suffix));
}

function hasBody(method: string): boolean {
  const upper = method.toUpperCase();
  return upper !== "GET" && upper !== "HEAD";
}

export function createMobiusApiClient(
  config: MobiusApiClientConfig = {},
): MobiusApiClient {
  const baseUrl = normalizeBaseUrl(config.baseUrl);
  const timeoutMs = config.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  const fetchImpl = config.fetch ?? fetch;
  const defaultHeaders: Record<string, string> = {
    Accept: "application/json",
    ...(config.clientHeaders ?? {}),
  };

  const etagCache = new Map<string, CachedResponse>();
  let memoryTokens: AuthTokens | null = config.initialTokens ?? null;
  let inflightRefresh: Promise<AuthTokens | null> | null = null;

  function readTokens(): AuthTokens | null {
    return config.getTokens ? config.getTokens() : memoryTokens;
  }

  function cacheSet(key: string, entry: CachedResponse) {
    if (etagCache.size >= MAX_ETAG_ENTRIES && !etagCache.has(key)) {
      const oldest = etagCache.keys().next().value;
      if (oldest !== undefined) etagCache.delete(oldest);
    }
    etagCache.set(key, entry);
  }

  async function refreshTokensOnce(
    failedAccessToken: string,
  ): Promise<AuthTokens | null> {
    if (!inflightRefresh) {
      const runRefresh = async (): Promise<AuthTokens | null> => {
        const current = readTokens();
        if (!current?.refreshToken) return null;

        // Another in-flight request or tab may have already rotated the token pair.
        if (current.accessToken && current.accessToken !== failedAccessToken) {
          return current;
        }

        try {
          const req = new Request(`${baseUrl}${REFRESH_PATH}`, {
            method: "POST",
            headers: {
              ...defaultHeaders,
              "Content-Type": "application/json",
            },
            body: JSON.stringify({ refresh_token: current.refreshToken }),
            ...(config.withCredentials ? { credentials: "include" } : {}),
          });
          const res = await fetchWithDeadline(req, timeoutMs, fetchImpl);
          if (res.status === 401 || res.status === 403) {
            memoryTokens = null;
            await config.onSessionRevoked?.();
            return null;
          }
          if (!res.ok) {
            return null;
          }
          const body = (await res.json()) as {
            data?: Partial<TokenPair>;
          };
          const pair = body?.data;
          if (!pair?.access_token || !pair.refresh_token) {
            return null;
          }
          const nextPair: TokenPair = {
            access_token: pair.access_token,
            refresh_token: pair.refresh_token,
            expires_in:
              typeof pair.expires_in === "number" ? pair.expires_in : 900,
          };
          const nextTokens: AuthTokens = {
            accessToken: nextPair.access_token,
            refreshToken: nextPair.refresh_token,
          };
          memoryTokens = nextTokens;
          await config.onTokensRefreshed?.(nextPair);
          return nextTokens;
        } catch {
          return null;
        }
      };

      const task = config.withRefreshLock
        ? config.withRefreshLock(runRefresh)
        : runRefresh();

      inflightRefresh = task.finally(() => {
        inflightRefresh = null;
      });
    }

    return inflightRefresh;
  }

  async function managedFetch(request: Request): Promise<Response> {
    const pathname = extractPathname(request.url);
    const isPublicAuth = PUBLIC_AUTH_PATHS.has(pathname);
    const isGet = request.method.toUpperCase() === "GET";
    const cacheKey = isGet ? request.url : null;
    const bypassCache = request.headers.get("X-Mobius-Bypass-Cache") === "1";

    const prepare = (
      source: Request,
      accessToken?: string,
      includeETag = true,
    ): Request => {
      const headers = new Headers(source.headers);
      headers.delete("X-Mobius-Bypass-Cache");
      for (const [k, v] of Object.entries(defaultHeaders)) {
        if (!headers.has(k)) headers.set(k, v);
      }
      if (!isPublicAuth && accessToken && !headers.has("Authorization")) {
        headers.set("Authorization", `Bearer ${accessToken}`);
      }
      if (includeETag && cacheKey && !bypassCache) {
        const cached = etagCache.get(cacheKey);
        if (cached) {
          headers.set("If-None-Match", cached.etag);
        }
      }
      return new Request(source, {
        headers,
        ...(config.withCredentials ? { credentials: "include" } : {}),
      });
    };

    const effectiveTimeout = isLongRoute(pathname)
      ? Math.max(timeoutMs, LONG_TIMEOUT_MS)
      : timeoutMs;

    const tokens = readTokens();
    const initialToken = tokens?.accessToken;
    const canRetryAuth = !isPublicAuth && Boolean(tokens?.refreshToken);

    // Clone before the first attempt so a 401 retry can safely re-send request bodies.
    let retrySource: Request | null = null;
    if (canRetryAuth) {
      if (hasBody(request.method)) {
        try {
          retrySource = request.clone();
        } catch {
          retrySource = null;
        }
      } else {
        retrySource = request;
      }
    }

    let response = await fetchWithDeadline(
      prepare(request, initialToken, true),
      effectiveTimeout,
      fetchImpl,
    );

    // Single-flight transparent refresh on 401 for authenticated requests.
    if (response.status === 401 && canRetryAuth && retrySource) {
      const refreshed = await refreshTokensOnce(initialToken ?? "");
      if (refreshed?.accessToken) {
        response = await fetchWithDeadline(
          prepare(retrySource, refreshed.accessToken, true),
          effectiveTimeout,
          fetchImpl,
        );
      }
    }

    // Serve cached body on 304 Not Modified to save radio & parsing battery.
    if (response.status === 304 && cacheKey) {
      const cached = etagCache.get(cacheKey);
      if (cached) {
        return new Response(cached.body, {
          status: 200,
          headers: {
            "Content-Type": cached.contentType,
            ETag: cached.etag,
            "X-Mobius-Cache": "HIT",
          },
        });
      }
      // Fallback if cache entry was evicted mid-flight.
      response = await fetchWithDeadline(
        prepare(request, readTokens()?.accessToken, false),
        effectiveTimeout,
        fetchImpl,
      );
    }

    if (response.ok && cacheKey) {
      const etag = response.headers.get("ETag");
      if (etag) {
        const body = await response.clone().text();
        cacheSet(cacheKey, {
          etag,
          body,
          contentType:
            response.headers.get("Content-Type") ?? "application/json",
        });
      }
    }

    return response;
  }

  const raw = createClient<paths>({
    baseUrl,
    fetch: managedFetch,
  });

  return {
    raw,
    baseUrl,
    setTokens(tokens) {
      memoryTokens = tokens;
    },
    async getAccessToken(forceRefresh = false) {
      const current = readTokens();
      if (!current) return null;
      if (!forceRefresh && current.accessToken) return current.accessToken;
      const refreshed = await refreshTokensOnce(current.accessToken);
      return refreshed?.accessToken ?? null;
    },
    clearCache() {
      etagCache.clear();
    },
    auth: createAuthEndpoints(raw, baseUrl, managedFetch),
    account: createAccountEndpoints(raw),
    providers: createProvidersEndpoints(raw),
    models: createModelsEndpoints(raw),
    profiles: createProfilesEndpoints(raw),
    harnesses: createHarnessesEndpoints(raw),
    sandboxes: createSandboxesEndpoints(raw),
    projects: createProjectsEndpoints(raw),
    sessions: createSessionsEndpoints(raw, baseUrl, managedFetch),
    tasks: createTasksEndpoints(raw),
    monitoring: createMonitoringEndpoints(raw),
    system: createSystemEndpoints(raw),
  };
}
