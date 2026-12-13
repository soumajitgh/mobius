import type { MonitoringSandbox } from "./use-monitoring";

export type SortMode = "cpu" | "mem";

export function visibleSandboxes(
  sandboxes: readonly MonitoringSandbox[],
  query: string,
  sort: SortMode,
  showStopped: boolean,
) {
  const term = query.trim().toLowerCase();
  // Search the complete snapshot, even when stopped sessions are collapsed.
  return sandboxes
    .filter((s) =>
      term
        ? [s.name, s.project_name].some((name) =>
            name?.toLowerCase().includes(term),
          )
        : s.running || showStopped,
    )
    .sort((a, b) => {
      if (a.running !== b.running) return a.running ? -1 : 1;
      if (!a.running) return 0;
      if (sort === "mem") return b.mem_used_bytes - a.mem_used_bytes;
      if (a.warm !== b.warm) return a.warm ? -1 : 1;
      return b.cpu_percent - a.cpu_percent;
    });
}
