import type { Client } from "openapi-fetch";
import { apiErrorFromResponse } from "../errors.js";
import { assertOk, unwrapData } from "../http.js";
import type {
  AttachmentUploadFile,
  CreateSessionInput,
  IdempotentRequestOptions,
  paths,
  PushBranchInput,
  RequestOptions,
  SendMessagePayload,
  Session,
  SessionAttachment,
  SessionChanges,
  SessionChangesQuery,
  SessionCommandList,
  SessionEditorLaunch,
  SessionEventPage,
  SessionEventsQuery,
  SessionFileList,
  SessionList,
  SessionListQuery,
  SessionMetrics,
  SessionMetricsQuery,
  SessionPRDraft,
  SessionPullRequestSync,
  SessionPullRequestView,
  SessionTurn,
  SubmitPullRequestInput,
  UpdateSessionInput,
} from "../types.js";

export type SessionsEndpoints = {
  list: (params?: SessionListQuery & RequestOptions) => Promise<SessionList>;
  create: (
    body: CreateSessionInput,
    options?: IdempotentRequestOptions,
  ) => Promise<Session>;
  get: (sessionId: string, options?: RequestOptions) => Promise<Session>;
  update: (
    sessionId: string,
    body: UpdateSessionInput,
    options?: RequestOptions,
  ) => Promise<Session>;
  delete: (sessionId: string, options?: RequestOptions) => Promise<void>;
  startRuntime: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<Session>;
  stopRuntime: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<Session>;
  listEvents: (
    sessionId: string,
    params?: SessionEventsQuery & RequestOptions,
  ) => Promise<SessionEventPage>;
  createTurn: (
    sessionId: string,
    input: SendMessagePayload,
    options?: IdempotentRequestOptions,
  ) => Promise<SessionTurn>;
  getTurn: (
    sessionId: string,
    turnId: string,
    options?: RequestOptions,
  ) => Promise<SessionTurn>;
  cancelTurn: (
    sessionId: string,
    turnId: string,
    options?: RequestOptions,
  ) => Promise<void>;
  replyPermission: (
    sessionId: string,
    permissionId: string,
    optionId: string,
    options?: RequestOptions,
  ) => Promise<void>;
  listCommands: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<SessionCommandList>;
  listFiles: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<SessionFileList>;
  getChanges: (
    sessionId: string,
    params?: SessionChangesQuery & RequestOptions,
  ) => Promise<SessionChanges>;
  uploadAttachment: (
    sessionId: string,
    file: AttachmentUploadFile,
    options?: RequestOptions,
  ) => Promise<SessionAttachment>;
  getAttachment: (
    sessionId: string,
    attachmentId: string,
    options?: RequestOptions,
  ) => Promise<Blob>;
  attachmentUrl: (sessionId: string, attachmentId: string) => string;
  getPullRequest: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<SessionPullRequestView>;
  draftPullRequest: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<SessionPRDraft>;
  submitPullRequest: (
    sessionId: string,
    body: SubmitPullRequestInput,
    options?: IdempotentRequestOptions,
  ) => Promise<SessionTurn>;
  syncPullRequest: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<SessionPullRequestSync>;
  pushBranch: (
    sessionId: string,
    body?: PushBranchInput,
    options?: IdempotentRequestOptions,
  ) => Promise<SessionTurn>;
  getMetrics: (
    sessionId: string,
    params?: SessionMetricsQuery & RequestOptions,
  ) => Promise<SessionMetrics>;
  openEditor: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<SessionEditorLaunch>;
};

export function createSessionsEndpoints(
  raw: Client<paths>,
  baseUrl: string,
  managedFetch: (request: Request) => Promise<Response>,
): SessionsEndpoints {
  const idempotencyHeader = (key?: string) =>
    key ? { "Idempotency-Key": key } : undefined;

  return {
    async list(params) {
      return unwrapData(
        await raw.GET("/api/v1/sessions", {
          params: params
            ? {
                query: {
                  cursor: params.cursor,
                  project_id: params.project_id,
                  query: params.query,
                  sort: params.sort,
                  filter: params.filter,
                  limit: params.limit,
                },
              }
            : undefined,
          signal: params?.signal,
        }),
      );
    },
    async create(body, options) {
      return unwrapData(
        await raw.POST("/api/v1/sessions", {
          body,
          params: options?.idempotencyKey
            ? { header: idempotencyHeader(options.idempotencyKey) }
            : undefined,
          signal: options?.signal,
        }),
      );
    },
    async get(sessionId, options) {
      return unwrapData(
        await raw.GET("/api/v1/sessions/{sessionId}", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async update(sessionId, body, options) {
      return unwrapData(
        await raw.PATCH("/api/v1/sessions/{sessionId}", {
          params: { path: { sessionId } },
          body,
          signal: options?.signal,
        }),
      );
    },
    async delete(sessionId, options) {
      assertOk(
        await raw.DELETE("/api/v1/sessions/{sessionId}", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async startRuntime(sessionId, options) {
      return unwrapData(
        await raw.PUT("/api/v1/sessions/{sessionId}/runtime", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async stopRuntime(sessionId, options) {
      return unwrapData(
        await raw.DELETE("/api/v1/sessions/{sessionId}/runtime", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async listEvents(sessionId, params) {
      return unwrapData(
        await raw.GET("/api/v1/sessions/{sessionId}/events", {
          params: {
            path: { sessionId },
            query: {
              after: params?.after,
              limit: params?.limit,
            },
          },
          signal: params?.signal,
        }),
      );
    },
    async createTurn(sessionId, input, options) {
      const body = typeof input === "string" ? { text: input } : input;
      return unwrapData(
        await raw.POST("/api/v1/sessions/{sessionId}/turns", {
          params: {
            path: { sessionId },
            header: idempotencyHeader(options?.idempotencyKey),
          },
          body,
          signal: options?.signal,
        }),
      );
    },
    async getTurn(sessionId, turnId, options) {
      return unwrapData(
        await raw.GET("/api/v1/sessions/{sessionId}/turns/{turnId}", {
          params: { path: { sessionId, turnId } },
          signal: options?.signal,
        }),
      );
    },
    async cancelTurn(sessionId, turnId, options) {
      assertOk(
        await raw.POST("/api/v1/sessions/{sessionId}/turns/{turnId}/cancel", {
          params: { path: { sessionId, turnId } },
          signal: options?.signal,
        }),
      );
    },
    async replyPermission(sessionId, permissionId, optionId, options) {
      assertOk(
        await raw.PATCH(
          "/api/v1/sessions/{sessionId}/permissions/{permissionId}",
          {
            params: { path: { sessionId, permissionId } },
            body: { option_id: optionId },
            signal: options?.signal,
          },
        ),
      );
    },
    async listCommands(sessionId, options) {
      return unwrapData(
        await raw.GET("/api/v1/sessions/{sessionId}/commands", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async listFiles(sessionId, options) {
      return unwrapData(
        await raw.GET("/api/v1/sessions/{sessionId}/workspace/files", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async getChanges(sessionId, params) {
      return unwrapData(
        await raw.GET("/api/v1/sessions/{sessionId}/workspace/changes", {
          params: {
            path: { sessionId },
            query: {
              include_hunks: params?.include_hunks,
              path: params?.path,
            },
          },
          signal: params?.signal,
        }),
      );
    },
    async uploadAttachment(sessionId, file, options) {
      const form = new FormData();
      if ("uri" in file) {
        form.append("file", {
          uri: file.uri,
          name: file.name,
          type: file.type,
        } as unknown as Blob);
      } else {
        form.append("file", file, file.name ?? "attachment");
      }

      const url = `${baseUrl}/api/v1/sessions/${encodeURIComponent(sessionId)}/attachments`;
      const response = await managedFetch(
        new Request(url, {
          method: "POST",
          body: form,
          signal: options?.signal,
        }),
      );

      let body: unknown;
      try {
        body = await response.json();
      } catch {
        body = undefined;
      }
      if (!response.ok) {
        throw apiErrorFromResponse(response, body);
      }
      const envelope = body as { data?: SessionAttachment } | undefined;
      if (!envelope?.data) {
        throw apiErrorFromResponse(response, body);
      }
      return envelope.data;
    },
    async getAttachment(sessionId, attachmentId, options) {
      const url = `${baseUrl}/api/v1/sessions/${encodeURIComponent(sessionId)}/attachments/${encodeURIComponent(attachmentId)}`;
      const response = await managedFetch(
        new Request(url, {
          method: "GET",
          headers: { Accept: "*/*" },
          signal: options?.signal,
        }),
      );
      if (!response.ok) {
        let body: unknown;
        try {
          body = await response.json();
        } catch {
          body = undefined;
        }
        throw apiErrorFromResponse(response, body);
      }
      return response.blob();
    },
    attachmentUrl(sessionId, attachmentId) {
      return `${baseUrl}/api/v1/sessions/${encodeURIComponent(sessionId)}/attachments/${encodeURIComponent(attachmentId)}`;
    },
    async getPullRequest(sessionId, options) {
      return unwrapData(
        await raw.GET("/api/v1/sessions/{sessionId}/git/pull-request", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async draftPullRequest(sessionId, options) {
      return unwrapData(
        await raw.POST("/api/v1/sessions/{sessionId}/git/pull-request/draft", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async submitPullRequest(sessionId, body, options) {
      return unwrapData(
        await raw.POST("/api/v1/sessions/{sessionId}/git/pull-request", {
          params: {
            path: { sessionId },
            header: idempotencyHeader(options?.idempotencyKey),
          },
          body,
          signal: options?.signal,
        }),
      );
    },
    async syncPullRequest(sessionId, options) {
      return unwrapData(
        await raw.POST("/api/v1/sessions/{sessionId}/git/pull-request/sync", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
    },
    async pushBranch(sessionId, body, options) {
      return unwrapData(
        await raw.POST("/api/v1/sessions/{sessionId}/git/push", {
          params: {
            path: { sessionId },
            header: idempotencyHeader(options?.idempotencyKey),
          },
          body: body ?? {},
          signal: options?.signal,
        }),
      );
    },
    async getMetrics(sessionId, params) {
      return unwrapData(
        await raw.GET("/api/v1/sessions/{sessionId}/metrics", {
          params: {
            path: { sessionId },
            query: {
              from: params?.from,
              to: params?.to,
            },
          },
          signal: params?.signal,
        }),
      );
    },
    async openEditor(sessionId, options) {
      const launch = unwrapData(
        await raw.POST("/api/v1/sessions/{sessionId}/editor", {
          params: { path: { sessionId } },
          signal: options?.signal,
        }),
      );
      if (launch.url.startsWith("/") && baseUrl) {
        return { ...launch, url: `${baseUrl}${launch.url}` };
      }
      return launch;
    },
  };
}
