import type { AxiosInstance } from "axios";
import type {
  CreateProjectInput,
  PageParams,
  Project,
  ProjectList,
  RequestOptions,
  SessionList,
  SessionListParams,
  UpdateProjectInput,
} from "../types.js";

export interface ProjectsEndpoints {
  list: (params?: PageParams) => Promise<ProjectList>;
  create: (body: CreateProjectInput) => Promise<Project>;
  get: (projectId: string, options?: RequestOptions) => Promise<Project>;
  update: (projectId: string, body: UpdateProjectInput) => Promise<Project>;
  delete: (projectId: string) => Promise<void>;
  listSessions: (
    projectId: string,
    params?: Omit<SessionListParams, "projectId">,
  ) => Promise<SessionList>;
}

export function createProjectsEndpoints(
  http: AxiosInstance,
): ProjectsEndpoints {
  return {
    async list(params) {
      const { data } = await http.get<ProjectList>("/api/v1/projects", {
        params: {
          cursor: params?.cursor,
          limit: params?.limit,
        },
        signal: params?.signal,
      });
      return data;
    },
    async create(body) {
      const { data } = await http.post<Project>("/api/v1/projects", body);
      return data;
    },
    async get(projectId, options) {
      const { data } = await http.get<Project>(
        `/api/v1/projects/${encodeURIComponent(projectId)}`,
        { signal: options?.signal },
      );
      return data;
    },
    async update(projectId, body) {
      const { data } = await http.patch<Project>(
        `/api/v1/projects/${encodeURIComponent(projectId)}`,
        body,
      );
      return data;
    },
    async delete(projectId) {
      await http.delete(`/api/v1/projects/${encodeURIComponent(projectId)}`);
    },
    async listSessions(projectId, params) {
      const { data } = await http.get<SessionList>("/api/v1/sessions", {
        params: {
          project_id: projectId,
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
  };
}
