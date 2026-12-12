import Constants from "expo-constants";
import createClient, { type Client } from "openapi-fetch";
import { Platform } from "react-native";

import type { PairedSession } from "@/core/auth/storage";

import { ApiError, apiErrorFromResponse } from "./errors";
import type { components, paths } from "./generated";

type TokenPair = components["schemas"]["TokenPair"];

type PageParams = {
  cursor?: string;
  limit?: number;
  signal?: AbortSignal;
};

type SessionListQuery = NonNullable<
  paths["/api/v1/projects/{projectId}/sessions"]["get"]["parameters"]["query"]
>;

export type SessionListParams = PageParams & {
  query?: string;
  sort?: SessionListQuery["sort"];
  filter?: SessionListQuery["filter"];
};

const DEFAULT_TIMEOUT_MS = 10_000;
const MAX_ETAG_ENTRIES = 64;
const REFRESH_PATH = "/api/v1/auth/refresh" satisfies keyof paths;

export type MobiusApiClientConfig = {
  baseUrl: string;
  initialSession: PairedSession | null;
  onSessionRefreshed: (session: PairedSession) => Promise<void> | void;
  onSessionRevoked: () => Promise<void> | void;
  timeoutMs?: number;
};

type CachedResponse = {
  etag: string;
  body: string;
  contentType: string;
};

export type MobiusApiClient = {
  /** Strongly-typed openapi-fetch client for all OpenAPI-documented routes. */
  raw: Client<paths>;
  /** Updates the active session tokens used for authenticated requests. */
  setSession: (session: PairedSession | null) => void;
  /** Clears cached conditional-request ETags (e.g., on unpair or pull-to-refresh). */
  clearCache: () => void;
  /** Convenience typed endpoints built on top of the shared authenticated client. */
  monitoring: {
    getSummary: (options?: {
      signal?: AbortSignal;
      bypassCache?: boolean;
    }) => Promise<components["schemas"]["MonitoringSummary"]>;
    getSeries: (params: {
      range?: components["schemas"]["MonitoringRange"];
      after?: number;
      maxPoints?: number;
      signal?: AbortSignal;
    }) => Promise<components["schemas"]["MonitoringSeries"]>;
  };
  projects: {
    list: (
      params?: PageParams,
    ) => Promise<components["schemas"]["ProjectList"]>;
    get: (
      projectId: string,
      options?: { signal?: AbortSignal },
    ) => Promise<components["schemas"]["Project"]>;
    update: (
      projectId: string,
      body: components["schemas"]["UpdateProjectInput"],
    ) => Promise<components["schemas"]["Project"]>;
    listSessions: (
      projectId: string,
      params?: SessionListParams,
    ) => Promise<components["schemas"]["ProjectSessionList"]>;
  };
};

function clientHeaders(): Record<string, string> {
  const version = Constants.expoConfig?.version ?? "1.0.0";
  return {
    Accept: "application/json",
    "X-Client-Platform": `mobile-${Platform.OS}`,
    "X-Client-Version": version,
  };
}

async function fetchWithDeadline(
  input: Request,
  timeoutMs: number,
): Promise<Response> {
  const controller = new AbortController();
  const upstream = input.signal;
  const onAbort = () => controller.abort();
  upstream?.addEventListener("abort", onAbort);
  if (upstream?.aborted) controller.abort();

  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeoutMs);

  try {
    return await fetch(input, { signal: controller.signal });
  } catch (error) {
    if (timedOut) {
      throw new ApiError({
        message: "The server did not respond in time.",
        status: 0,
        code: "timeout",
        isTimeout: true,
        cause: error,
      });
    }
    if (upstream?.aborted) {
      throw error;
    }
    throw new ApiError({
      message: "Could not reach the mobius server. Check your network.",
      status: 0,
      code: "network_error",
      isNetworkError: true,
      cause: error,
    });
  } finally {
    clearTimeout(timer);
    upstream?.removeEventListener("abort", onAbort);
  }
}

/**
 * Creates a reusable, authenticated, OpenAPI-typed REST client for the Mobius
 * mobile app with single-flight JWT refresh, timeouts, and ETag 304 caching.
 */
export function createMobiusApiClient(
  config: MobiusApiClientConfig,
): MobiusApiClient {
  const timeoutMs = config.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  const etagCache = new Map<string, CachedResponse>();
  let activeSession: PairedSession | null = config.initialSession;
  let inflightRefresh: Promise<PairedSession | null> | null = null;

  function cacheSet(key: string, entry: CachedResponse) {
    if (etagCache.size >= MAX_ETAG_ENTRIES && !etagCache.has(key)) {
      const oldest = etagCache.keys().next().value;
      if (oldest !== undefined) etagCache.delete(oldest);
    }
    etagCache.set(key, entry);
  }

  async function refreshTokensOnce(
    failedAccessToken: string,
  ): Promise<PairedSession | null> {
    const current = activeSession;
    if (!current) return null;

    // Another in-flight request may have already rotated the token pair.
    if (current.accessToken !== failedAccessToken) {
      return current;
    }

    if (!inflightRefresh) {
      inflightRefresh = (async () => {
        try {
          const req = new Request(current.serverUrl + REFRESH_PATH, {
            method: "POST",
            headers: {
              ...clientHeaders(),
              "Content-Type": "application/json",
            },
            body: JSON.stringify({ refresh_token: current.refreshToken }),
          });
          const res = await fetchWithDeadline(req, timeoutMs);
          if (res.status === 401 || res.status === 403) {
            activeSession = null;
            await config.onSessionRevoked();
            return null;
          }
          if (!res.ok) {
            return null;
          }
          const tokens = (await res.json()) as Partial<TokenPair>;
          if (!tokens.access_token || !tokens.refresh_token) {
            return null;
          }
          const next: PairedSession = {
            serverUrl: current.serverUrl,
            accessToken: tokens.access_token,
            refreshToken: tokens.refresh_token,
          };
          activeSession = next;
          await config.onSessionRefreshed(next);
          return next;
        } catch {
          return null;
        } finally {
          inflightRefresh = null;
        }
      })();
    }

    return inflightRefresh;
  }

  async function managedFetch(request: Request): Promise<Response> {
    const session = activeSession;
    const isGet = request.method.toUpperCase() === "GET";
    const cacheKey = isGet ? request.url : null;
    const bypassCache = request.headers.get("X-Mobius-Bypass-Cache") === "1";

    const prepare = (accessToken?: string, includeETag = true): Request => {
      const headers = new Headers(request.headers);
      headers.delete("X-Mobius-Bypass-Cache");
      for (const [k, v] of Object.entries(clientHeaders())) {
        if (!headers.has(k)) headers.set(k, v);
      }
      if (accessToken && !headers.has("Authorization")) {
        headers.set("Authorization", `Bearer ${accessToken}`);
      }
      if (includeETag && cacheKey && !bypassCache) {
        const cached = etagCache.get(cacheKey);
        if (cached) {
          headers.set("If-None-Match", cached.etag);
        }
      }
      return new Request(request, { headers });
    };

    const initialToken = session?.accessToken;
    let response = await fetchWithDeadline(prepare(initialToken), timeoutMs);

    // Single-flight transparent refresh on 401 for authenticated requests.
    if (response.status === 401 && initialToken) {
      const refreshed = await refreshTokensOnce(initialToken);
      if (refreshed) {
        response = await fetchWithDeadline(
          prepare(refreshed.accessToken, true),
          timeoutMs,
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
        prepare(activeSession?.accessToken, false),
        timeoutMs,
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
    baseUrl: config.baseUrl,
    fetch: managedFetch,
  });

  return {
    raw,
    setSession(next) {
      activeSession = next;
    },
    clearCache() {
      etagCache.clear();
    },
    monitoring: {
      async getSummary(options) {
        const { data, error, response } = await raw.GET(
          "/api/v1/monitoring/summary",
          {
            signal: options?.signal,
            headers: options?.bypassCache
              ? { "X-Mobius-Bypass-Cache": "1" }
              : undefined,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async getSeries(params) {
        const { data, error, response } = await raw.GET(
          "/api/v1/monitoring/series",
          {
            params: {
              query: {
                range: params.range,
                after: params.after,
                max_points: params.maxPoints,
              },
            },
            signal: params.signal,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
    },
    projects: {
      async list(params) {
        const { data, error, response } = await raw.GET("/api/v1/projects", {
          params: { query: { cursor: params?.cursor, limit: params?.limit } },
          signal: params?.signal,
        });
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async get(projectId, options) {
        const { data, error, response } = await raw.GET(
          "/api/v1/projects/{projectId}",
          {
            params: { path: { projectId } },
            signal: options?.signal,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async update(projectId, body) {
        const { data, error, response } = await raw.PATCH(
          "/api/v1/projects/{projectId}",
          { params: { path: { projectId } }, body },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async listSessions(projectId, params) {
        const { data, error, response } = await raw.GET(
          "/api/v1/projects/{projectId}/sessions",
          {
            params: {
              path: { projectId },
              query: {
                cursor: params?.cursor,
                limit: params?.limit,
                query: params?.query || undefined,
                sort: params?.sort,
                filter: params?.filter,
              },
            },
            signal: params?.signal,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
    },
  };
}
