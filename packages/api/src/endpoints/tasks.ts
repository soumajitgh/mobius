import type { Client } from "openapi-fetch";
import { unwrapData } from "../http.js";
import type {
  AgentTask,
  IdempotentRequestOptions,
  paths,
  RequestOptions,
  TaskBoard,
  TaskInput,
  TaskList,
  TasksListQuery,
} from "../types.js";

function generateIdempotencyKey(): string {
  if (
    typeof globalThis.crypto !== "undefined" &&
    typeof globalThis.crypto.randomUUID === "function"
  ) {
    return globalThis.crypto.randomUUID();
  }
  const partA = Date.now().toString(36);
  const partB = Math.random().toString(36).slice(2, 12);
  const partC = Math.random().toString(36).slice(2, 12);
  return `task-${partA}-${partB}${partC}`;
}

export type TasksEndpoints = {
  list: (params?: TasksListQuery & RequestOptions) => Promise<TaskList>;
  enqueue: (
    body: TaskInput,
    options?: IdempotentRequestOptions,
  ) => Promise<AgentTask>;
  get: (taskId: string, options?: RequestOptions) => Promise<AgentTask>;
  cancel: (taskId: string, options?: RequestOptions) => Promise<AgentTask>;
  getQueue: (options?: RequestOptions) => Promise<TaskBoard>;
};

export function createTasksEndpoints(raw: Client<paths>): TasksEndpoints {
  return {
    async list(params) {
      return unwrapData(
        await raw.GET("/api/v1/tasks", {
          params: params
            ? {
                query: {
                  cursor: params.cursor,
                  limit: params.limit,
                  session_id: params.session_id,
                  status: params.status,
                },
              }
            : undefined,
          signal: params?.signal,
        }),
      );
    },
    async enqueue(body, options) {
      const idempotencyKey =
        options?.idempotencyKey ?? generateIdempotencyKey();
      return unwrapData(
        await raw.POST("/api/v1/tasks", {
          params: {
            header: { "Idempotency-Key": idempotencyKey },
          },
          body,
          signal: options?.signal,
        }),
      );
    },
    async get(taskId, options) {
      return unwrapData(
        await raw.GET("/api/v1/tasks/{taskId}", {
          params: { path: { taskId } },
          signal: options?.signal,
        }),
      );
    },
    async cancel(taskId, options) {
      return unwrapData(
        await raw.POST("/api/v1/tasks/{taskId}/cancel", {
          params: { path: { taskId } },
          signal: options?.signal,
        }),
      );
    },
    async getQueue(options) {
      return unwrapData(
        await raw.GET("/api/v1/tasks/queue", { signal: options?.signal }),
      );
    },
  };
}
