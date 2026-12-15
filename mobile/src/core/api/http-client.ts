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
const LONG_TIMEOUT_MS = 30_000;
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

export type SendMessagePayload =
  string | components["schemas"]["SendMessageInput"];

export type AttachmentUploadFile = {
  uri: string;
  name: string;
  type: string;
};

export type MobiusApiClient = {
  /** Strongly-typed openapi-fetch client for all OpenAPI-documented routes. */
  raw: Client<paths>;
  /** Configured server base URL without trailing slash. */
  baseUrl: string;
  /** Updates the active session tokens used for authenticated requests. */
  setSession: (session: PairedSession | null) => void;
  /** Returns the current access token, optionally forcing a single-flight refresh. */
  getAccessToken: (forceRefresh?: boolean) => Promise<string | null>;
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
    ) => Promise<components["schemas"]["SessionList"]>;
  };
  account: {
    get: (options?: {
      signal?: AbortSignal;
    }) => Promise<components["schemas"]["Account"]>;
    update: (
      body: components["schemas"]["UpdateAccountInput"],
    ) => Promise<void>;
  };
  git: {
    sources: (options?: {
      signal?: AbortSignal;
    }) => Promise<components["schemas"]["GitSourceList"]>;
    setDefault: (provider: string) => Promise<void>;
  };
  agentCredentials: {
    list: (options?: {
      signal?: AbortSignal;
    }) => Promise<components["schemas"]["AgentCredential"][]>;
  };
  llmProfiles: {
    list: (options?: {
      signal?: AbortSignal;
    }) => Promise<components["schemas"]["LLMProfileList"]>;
    setDefault: (id: string) => Promise<void>;
    setStar: (id: string, starred: boolean) => Promise<void>;
  };
  harness: {
    getDefault: (options?: {
      signal?: AbortSignal;
    }) => Promise<components["schemas"]["DefaultHarness"]>;
    setDefault: (
      kind: components["schemas"]["SessionHarness"],
    ) => Promise<void>;
  };
  sessions: {
    list: (
      params?: SessionListParams & { projectId?: string },
    ) => Promise<components["schemas"]["SessionList"]>;
    create: (
      body: components["schemas"]["CreateSessionInput"],
    ) => Promise<components["schemas"]["Session"]>;
    get: (
      sessionId: string,
      options?: { signal?: AbortSignal },
    ) => Promise<components["schemas"]["Session"]>;
    update: (
      sessionId: string,
      body: components["schemas"]["UpdateSessionInput"],
    ) => Promise<components["schemas"]["Session"]>;
    delete: (sessionId: string) => Promise<void>;
    start: (sessionId: string) => Promise<components["schemas"]["Session"]>;
    listEvents: (
      sessionId: string,
      params?: { after?: number; limit?: number; signal?: AbortSignal },
    ) => Promise<components["schemas"]["SessionEventPage"]>;
    sendMessage: (
      sessionId: string,
      input: SendMessagePayload,
    ) => Promise<void>;
    listCommands: (
      sessionId: string,
      options?: { signal?: AbortSignal },
    ) => Promise<components["schemas"]["SessionCommandList"]>;
    listFiles: (
      sessionId: string,
      options?: { signal?: AbortSignal },
    ) => Promise<components["schemas"]["SessionFileList"]>;
    uploadAttachment: (
      sessionId: string,
      file: AttachmentUploadFile,
      options?: { signal?: AbortSignal },
    ) => Promise<components["schemas"]["SessionAttachment"]>;
    cancel: (sessionId: string) => Promise<void>;
    replyPermission: (
      sessionId: string,
      itemId: string,
      optionId: string,
    ) => Promise<void>;
    getChanges: (
      sessionId: string,
      params?: {
        includeHunks?: boolean;
        path?: string;
        signal?: AbortSignal;
      },
    ) => Promise<components["schemas"]["SessionChanges"]>;
    getPullRequest: (
      sessionId: string,
      options?: { signal?: AbortSignal },
    ) => Promise<components["schemas"]["SessionPullRequestView"]>;
    draftPullRequest: (
      sessionId: string,
    ) => Promise<components["schemas"]["SessionPRDraft"]>;
    submitPullRequest: (
      sessionId: string,
      body: components["schemas"]["SubmitPullRequestInput"],
    ) => Promise<void>;
    syncPullRequest: (
      sessionId: string,
    ) => Promise<components["schemas"]["SessionPullRequestSync"]>;
    pushBranch: (sessionId: string, commitMessage?: string) => Promise<void>;
    getMetrics: (
      sessionId: string,
      params?: { after?: number; signal?: AbortSignal },
    ) => Promise<components["schemas"]["SessionMetrics"]>;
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

    const pathname = request.url.split("?")[0] ?? "";
    const isLongRoute =
      pathname.endsWith("/changes") ||
      pathname.endsWith("/files") ||
      pathname.endsWith("/attachments") ||
      pathname.endsWith("/pull-request") ||
      pathname.endsWith("/pull-request/draft") ||
      pathname.endsWith("/pull-request/sync");
    const effectiveTimeout = isLongRoute
      ? Math.max(timeoutMs, LONG_TIMEOUT_MS)
      : timeoutMs;

    const initialToken = session?.accessToken;
    let response = await fetchWithDeadline(
      prepare(initialToken),
      effectiveTimeout,
    );

    // Single-flight transparent refresh on 401 for authenticated requests.
    if (response.status === 401 && initialToken) {
      const refreshed = await refreshTokensOnce(initialToken);
      if (refreshed) {
        response = await fetchWithDeadline(
          prepare(refreshed.accessToken, true),
          effectiveTimeout,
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
    baseUrl: config.baseUrl,
    setSession(next) {
      activeSession = next;
    },
    async getAccessToken(forceRefresh = false) {
      const current = activeSession;
      if (!current) return null;
      if (!forceRefresh) return current.accessToken;
      const refreshed = await refreshTokensOnce(current.accessToken);
      return refreshed?.accessToken ?? null;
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
    account: {
      async get(options) {
        const { data, error, response } = await raw.GET("/api/v1/auth/me", {
          signal: options?.signal,
        });
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async update(body) {
        const { error, response } = await raw.PATCH("/api/v1/auth/me", {
          body,
        });
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
    },
    git: {
      async sources(options) {
        const { data, error, response } = await raw.GET("/api/v1/git/sources", {
          signal: options?.signal,
        });
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async setDefault(provider) {
        const { error, response } = await raw.PUT("/api/v1/git/default", {
          body: { provider },
        });
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
    },
    agentCredentials: {
      async list(options) {
        const { data, error, response } = await raw.GET(
          "/api/v1/agent-credentials",
          { signal: options?.signal },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
    },
    llmProfiles: {
      async list(options) {
        const { data, error, response } = await raw.GET(
          "/api/v1/llm-profiles",
          {
            signal: options?.signal,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async setStar(id, starred) {
        const { error, response } = await raw.PUT("/api/v1/llm-profiles/star", {
          body: { id, starred },
        });
        if (!response.ok) throw apiErrorFromResponse(response, error);
      },
      async setDefault(id) {
        const { error, response } = await raw.PUT(
          "/api/v1/llm-profiles/default",
          { body: { id } },
        );
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
    },
    harness: {
      async getDefault(options) {
        const { data, error, response } = await raw.GET(
          "/api/v1/harness/default",
          { signal: options?.signal },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async setDefault(kind) {
        const { error, response } = await raw.PUT("/api/v1/harness/default", {
          body: { harness_kind: kind },
        });
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
    },
    sessions: {
      async list(params) {
        const { data, error, response } = await raw.GET("/api/v1/sessions", {
          params: {
            query: {
              project_id: params?.projectId || undefined,
              cursor: params?.cursor,
              limit: params?.limit,
              query: params?.query || undefined,
              sort: params?.sort,
              filter: params?.filter,
            },
          },
          signal: params?.signal,
        });
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async create(body) {
        const { data, error, response } = await raw.POST("/api/v1/sessions", {
          body,
        });
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async get(sessionId, options) {
        const { data, error, response } = await raw.GET(
          "/api/v1/sessions/{sessionId}",
          {
            params: { path: { sessionId } },
            signal: options?.signal,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async update(sessionId, body) {
        const { data, error, response } = await raw.PATCH(
          "/api/v1/sessions/{sessionId}",
          {
            params: { path: { sessionId } },
            body,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async delete(sessionId) {
        const { error, response } = await raw.DELETE(
          "/api/v1/sessions/{sessionId}",
          {
            params: { path: { sessionId } },
          },
        );
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
      async start(sessionId) {
        const { data, error, response } = await raw.POST(
          "/api/v1/sessions/{sessionId}/start",
          {
            params: { path: { sessionId } },
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async listEvents(sessionId, params) {
        const { data, error, response } = await raw.GET(
          "/api/v1/sessions/{sessionId}/events",
          {
            params: {
              path: { sessionId },
              query: {
                after: params?.after,
                limit: params?.limit,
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
      async sendMessage(sessionId, input) {
        const body: components["schemas"]["SendMessageInput"] =
          typeof input === "string" ? { text: input } : input;
        const { error, response } = await raw.POST(
          "/api/v1/sessions/{sessionId}/messages",
          {
            params: { path: { sessionId } },
            body,
          },
        );
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
      async listCommands(sessionId, options) {
        const { data, error, response } = await raw.GET(
          "/api/v1/sessions/{sessionId}/commands",
          {
            params: { path: { sessionId } },
            signal: options?.signal,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async listFiles(sessionId, options) {
        const { data, error, response } = await raw.GET(
          "/api/v1/sessions/{sessionId}/files",
          {
            params: { path: { sessionId } },
            signal: options?.signal,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async uploadAttachment(sessionId, file, options) {
        const form = new FormData();
        form.append("file", {
          uri: file.uri,
          name: file.name,
          type: file.type,
        } as unknown as Blob);
        const url = `${config.baseUrl.replace(/\/+$/, "")}/api/v1/sessions/${encodeURIComponent(sessionId)}/attachments`;
        const req = new Request(url, {
          method: "POST",
          body: form,
          signal: options?.signal,
        });
        const response = await managedFetch(req);
        if (!response.ok) {
          let parsed: unknown;
          try {
            parsed = await response.json();
          } catch {
            parsed = undefined;
          }
          throw apiErrorFromResponse(response, parsed);
        }
        return (await response.json()) as components["schemas"]["SessionAttachment"];
      },
      async cancel(sessionId) {
        const { error, response } = await raw.POST(
          "/api/v1/sessions/{sessionId}/cancel",
          {
            params: { path: { sessionId } },
          },
        );
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
      async replyPermission(sessionId, itemId, optionId) {
        const { error, response } = await raw.POST(
          "/api/v1/sessions/{sessionId}/permissions/{itemId}",
          {
            params: { path: { sessionId, itemId } },
            body: { option_id: optionId },
          },
        );
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
      async getChanges(sessionId, params) {
        const { data, error, response } = await raw.GET(
          "/api/v1/sessions/{sessionId}/changes",
          {
            params: {
              path: { sessionId },
              query: {
                include_hunks: params?.includeHunks,
                path: params?.path || undefined,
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
      async getPullRequest(sessionId, options) {
        const { data, error, response } = await raw.GET(
          "/api/v1/sessions/{sessionId}/pull-request",
          {
            params: { path: { sessionId } },
            signal: options?.signal,
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async draftPullRequest(sessionId) {
        const { data, error, response } = await raw.POST(
          "/api/v1/sessions/{sessionId}/pull-request/draft",
          {
            params: { path: { sessionId } },
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async submitPullRequest(sessionId, body) {
        const { error, response } = await raw.POST(
          "/api/v1/sessions/{sessionId}/pull-request",
          {
            params: { path: { sessionId } },
            body,
          },
        );
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
      async syncPullRequest(sessionId) {
        const { data, error, response } = await raw.POST(
          "/api/v1/sessions/{sessionId}/pull-request/sync",
          {
            params: { path: { sessionId } },
          },
        );
        if (error !== undefined || !data) {
          throw apiErrorFromResponse(response, error);
        }
        return data;
      },
      async pushBranch(sessionId, commitMessage) {
        const { error, response } = await raw.POST(
          "/api/v1/sessions/{sessionId}/push",
          {
            params: { path: { sessionId } },
            body: commitMessage ? { commit_message: commitMessage } : {},
          },
        );
        if (!response.ok) {
          throw apiErrorFromResponse(response, error);
        }
      },
      async getMetrics(sessionId, params) {
        const { data, error, response } = await raw.GET(
          "/api/v1/sessions/{sessionId}/metrics",
          {
            params: {
              path: { sessionId },
              query: { after: params?.after },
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
