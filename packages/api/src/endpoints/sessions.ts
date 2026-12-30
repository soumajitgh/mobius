import type { AxiosInstance } from "axios";
import type {
  AttachmentUploadFile,
  CreateSessionInput,
  RequestOptions,
  SendMessageInput,
  SendMessagePayload,
  Session,
  SessionAttachment,
  SessionChanges,
  SessionCommandList,
  SessionEditorLaunch,
  SessionEventPage,
  SessionFileList,
  SessionList,
  SessionListParams,
  SessionMetrics,
  SessionPRDraft,
  SessionPullRequestSync,
  SessionPullRequestView,
  SubmitPullRequestInput,
  UpdateSessionInput,
} from "../types.js";

const LONG_TIMEOUT_MS = 30_000;

export interface SessionsEndpoints {
  list: (params?: SessionListParams) => Promise<SessionList>;
  create: (body: CreateSessionInput) => Promise<Session>;
  get: (sessionId: string, options?: RequestOptions) => Promise<Session>;
  update: (sessionId: string, body: UpdateSessionInput) => Promise<Session>;
  delete: (sessionId: string) => Promise<void>;
  start: (sessionId: string) => Promise<Session>;
  listEvents: (
    sessionId: string,
    params?: RequestOptions & { after?: number; limit?: number },
  ) => Promise<SessionEventPage>;
  sendMessage: (sessionId: string, input: SendMessagePayload) => Promise<void>;
  listCommands: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<SessionCommandList>;
  listFiles: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<SessionFileList>;
  uploadAttachment: (
    sessionId: string,
    file: AttachmentUploadFile,
    options?: RequestOptions,
  ) => Promise<SessionAttachment>;
  attachmentUrl: (sessionId: string, attachmentId: string) => string;
  cancel: (sessionId: string) => Promise<void>;
  replyPermission: (
    sessionId: string,
    itemId: string,
    optionId: string,
  ) => Promise<void>;
  getChanges: (
    sessionId: string,
    params?: RequestOptions & { includeHunks?: boolean; path?: string },
  ) => Promise<SessionChanges>;
  getPullRequest: (
    sessionId: string,
    options?: RequestOptions,
  ) => Promise<SessionPullRequestView>;
  draftPullRequest: (sessionId: string) => Promise<SessionPRDraft>;
  submitPullRequest: (
    sessionId: string,
    body: SubmitPullRequestInput,
  ) => Promise<void>;
  syncPullRequest: (sessionId: string) => Promise<SessionPullRequestSync>;
  pushBranch: (sessionId: string, commitMessage?: string) => Promise<void>;
  getMetrics: (
    sessionId: string,
    params?: RequestOptions & { after?: number },
  ) => Promise<SessionMetrics>;
  openEditor: (sessionId: string) => Promise<SessionEditorLaunch>;
}

export function createSessionsEndpoints(
  http: AxiosInstance,
  baseUrl: string,
): SessionsEndpoints {
  const normalizedBase = baseUrl.replace(/\/+$/, "");

  return {
    async list(params) {
      const { data } = await http.get<SessionList>("/api/v1/sessions", {
        params: {
          project_id: params?.projectId || undefined,
          cursor: params?.cursor,
          limit: params?.limit,
          query: params?.query || undefined,
          sort: params?.sort,
          filter: params?.filter,
        },
        signal: params?.signal,
      });
      return data;
    },
    async create(body) {
      const { data } = await http.post<Session>("/api/v1/sessions", body);
      return data;
    },
    async get(sessionId, options) {
      const { data } = await http.get<Session>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}`,
        { signal: options?.signal },
      );
      return data;
    },
    async update(sessionId, body) {
      const { data } = await http.patch<Session>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}`,
        body,
      );
      return data;
    },
    async delete(sessionId) {
      await http.delete(`/api/v1/sessions/${encodeURIComponent(sessionId)}`);
    },
    async start(sessionId) {
      const { data } = await http.post<Session>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/start`,
      );
      return data;
    },
    async listEvents(sessionId, params) {
      const { data } = await http.get<SessionEventPage>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/events`,
        {
          params: {
            after: params?.after,
            limit: params?.limit,
          },
          signal: params?.signal,
        },
      );
      return data;
    },
    async sendMessage(sessionId, input) {
      const body: SendMessageInput =
        typeof input === "string" ? { text: input } : input;
      await http.post(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/messages`,
        body,
      );
    },
    async listCommands(sessionId, options) {
      const { data } = await http.get<SessionCommandList>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/commands`,
        { signal: options?.signal },
      );
      return data;
    },
    async listFiles(sessionId, options) {
      const { data } = await http.get<SessionFileList>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/files`,
        { signal: options?.signal, timeout: LONG_TIMEOUT_MS },
      );
      return data;
    },
    async uploadAttachment(sessionId, input, options) {
      const form = new FormData();
      if ("file" in input) {
        if (input.name) {
          form.append("file", input.file, input.name);
        } else {
          form.append("file", input.file);
        }
      } else {
        form.append("file", {
          uri: input.uri,
          name: input.name,
          type: input.type,
        } as unknown as Blob);
      }
      const { data } = await http.post<SessionAttachment>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/attachments`,
        form,
        {
          signal: options?.signal,
          timeout: LONG_TIMEOUT_MS,
        },
      );
      return data;
    },
    attachmentUrl(sessionId, attachmentId) {
      return `${normalizedBase}/api/v1/sessions/${encodeURIComponent(sessionId)}/attachments/${encodeURIComponent(attachmentId)}`;
    },
    async cancel(sessionId) {
      await http.post(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/cancel`,
      );
    },
    async replyPermission(sessionId, itemId, optionId) {
      await http.post(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/permissions/${encodeURIComponent(itemId)}`,
        { option_id: optionId },
      );
    },
    async getChanges(sessionId, params) {
      const { data } = await http.get<SessionChanges>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/changes`,
        {
          params: {
            include_hunks: params?.includeHunks,
            path: params?.path || undefined,
          },
          signal: params?.signal,
          timeout: LONG_TIMEOUT_MS,
        },
      );
      return data;
    },
    async getPullRequest(sessionId, options) {
      const { data } = await http.get<SessionPullRequestView>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/pull-request`,
        { signal: options?.signal, timeout: LONG_TIMEOUT_MS },
      );
      return data;
    },
    async draftPullRequest(sessionId) {
      const { data } = await http.post<SessionPRDraft>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/pull-request/draft`,
        undefined,
        { timeout: LONG_TIMEOUT_MS },
      );
      return data;
    },
    async submitPullRequest(sessionId, body) {
      await http.post(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/pull-request`,
        body,
        { timeout: LONG_TIMEOUT_MS },
      );
    },
    async syncPullRequest(sessionId) {
      const { data } = await http.post<SessionPullRequestSync>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/pull-request/sync`,
        undefined,
        { timeout: LONG_TIMEOUT_MS },
      );
      return data;
    },
    async pushBranch(sessionId, commitMessage) {
      await http.post(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/push`,
        commitMessage ? { commit_message: commitMessage } : {},
        { timeout: LONG_TIMEOUT_MS },
      );
    },
    async getMetrics(sessionId, params) {
      const { data } = await http.get<SessionMetrics>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/metrics`,
        {
          params: { after: params?.after },
          signal: params?.signal,
        },
      );
      return data;
    },
    async openEditor(sessionId) {
      const { data } = await http.post<SessionEditorLaunch>(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}/editor`,
        undefined,
        { timeout: LONG_TIMEOUT_MS },
      );
      if (normalizedBase && data.url.startsWith("/")) {
        return { ...data, url: `${normalizedBase}${data.url}` };
      }
      return data;
    },
  };
}
