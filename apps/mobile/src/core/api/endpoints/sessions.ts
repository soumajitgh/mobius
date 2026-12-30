import type { MobiusApiClient } from "../http-client";
import { apiErrorFromResponse } from "../errors";
import type { components } from "../generated";
export function sessionsEndpoints(
  raw: MobiusApiClient["raw"],
  baseUrl: string,
  managedFetch: (request: Request) => Promise<Response>,
): MobiusApiClient["sessions"] {
  return {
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
      const url = `${baseUrl.replace(/\/+$/, "")}/api/v1/sessions/${encodeURIComponent(sessionId)}/attachments`;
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
  };
}
