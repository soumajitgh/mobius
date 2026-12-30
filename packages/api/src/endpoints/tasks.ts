import type { AxiosInstance } from "axios";
import type {
  AgentTask,
  RequestOptions,
  TaskBoard,
  TaskInput,
} from "../types.js";

export interface TasksEndpoints {
  list: (options?: RequestOptions) => Promise<TaskBoard>;
  enqueue: (body: TaskInput) => Promise<AgentTask>;
  cancel: (taskId: string) => Promise<AgentTask>;
}

export function createTasksEndpoints(http: AxiosInstance): TasksEndpoints {
  return {
    async list(options) {
      const { data } = await http.get<TaskBoard>("/api/v1/tasks", {
        signal: options?.signal,
      });
      return data;
    },
    async enqueue(body) {
      const { data } = await http.post<AgentTask>("/api/v1/tasks", body);
      return data;
    },
    async cancel(taskId) {
      const { data } = await http.post<AgentTask>(
        `/api/v1/tasks/${encodeURIComponent(taskId)}/cancel`,
      );
      return data;
    },
  };
}
