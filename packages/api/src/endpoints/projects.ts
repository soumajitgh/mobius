import type { Client } from "openapi-fetch";
import { assertOk, unwrapData } from "../http.js";
import type {
  CreateProjectInput,
  paths,
  Project,
  ProjectList,
  ProjectsListQuery,
  RequestOptions,
  UpdateProjectInput,
} from "../types.js";

export type ProjectsEndpoints = {
  list: (params?: ProjectsListQuery & RequestOptions) => Promise<ProjectList>;
  create: (
    body: CreateProjectInput,
    options?: RequestOptions,
  ) => Promise<Project>;
  get: (projectId: string, options?: RequestOptions) => Promise<Project>;
  update: (
    projectId: string,
    body: UpdateProjectInput,
    options?: RequestOptions,
  ) => Promise<Project>;
  delete: (projectId: string, options?: RequestOptions) => Promise<void>;
};

export function createProjectsEndpoints(raw: Client<paths>): ProjectsEndpoints {
  return {
    async list(params) {
      return unwrapData(
        await raw.GET("/api/v1/projects", {
          params: params
            ? {
                query: {
                  query: params.query,
                  sort: params.sort,
                  starred: params.starred,
                  cursor: params.cursor,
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
        await raw.POST("/api/v1/projects", { body, signal: options?.signal }),
      );
    },
    async get(projectId, options) {
      return unwrapData(
        await raw.GET("/api/v1/projects/{projectId}", {
          params: { path: { projectId } },
          signal: options?.signal,
        }),
      );
    },
    async update(projectId, body, options) {
      return unwrapData(
        await raw.PATCH("/api/v1/projects/{projectId}", {
          params: { path: { projectId } },
          body,
          signal: options?.signal,
        }),
      );
    },
    async delete(projectId, options) {
      assertOk(
        await raw.DELETE("/api/v1/projects/{projectId}", {
          params: { path: { projectId } },
          signal: options?.signal,
        }),
      );
    },
  };
}
