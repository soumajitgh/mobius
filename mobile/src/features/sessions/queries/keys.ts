export const sessionKeys = {
  all: ["sessions"] as const,
  detail: (id: string) => ["sessions", "detail", id] as const,
  changes: (id: string) => ["sessions", "changes", id] as const,
  commands: (id: string) => ["sessions", "commands", id] as const,
  files: (id: string) => ["sessions", "files", id] as const,
  pullRequest: (id: string) => ["sessions", "pull-request", id] as const,
  metrics: (id: string) => ["sessions", "metrics", id] as const,
};
