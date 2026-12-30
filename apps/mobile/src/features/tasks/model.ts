import type { components } from "@/core/api";

export type Task = components["schemas"]["AgentTask"];
export type TaskMode = components["schemas"]["TaskMode"];
export type Column = "queue" | "running" | "history";

export const modes = {
  auto: "Auto",
  one: "1 at a time",
  two: "Up to 2",
  four: "Up to 4",
  paused: "Paused",
} as const;

export function taskColumn(status: Task["status"]): Column {
  switch (status) {
    case "queued":
      return "queue";
    case "approval":
    case "running":
      return "running";
    default:
      return "history";
  }
}

export function taskGroups(tasks: Task[]) {
  const groups: Record<Column, Task[]> = {
    running: [],
    queue: [],
    history: [],
  };
  for (const task of tasks) groups[taskColumn(task.status)].push(task);
  return groups;
}
