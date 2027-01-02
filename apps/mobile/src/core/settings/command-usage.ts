const FRECENCY_HALF_LIFE_MS = 7 * 24 * 60 * 60 * 1000;

export const MAX_COMMAND_USAGE_RECORDS = 200;

export type CommandUsageRecord = {
  harnessKind: string;
  projectId: string;
  commandName: string;
  count: number;
  frecency: number;
  lastUsedAt: number;
};

export function commandUsageKey(
  harnessKind: string,
  projectId: string,
  commandName: string,
): string {
  return `${harnessKind}\0${projectId}\0${commandName}`;
}

export function nextCommandUsage(
  prev: CommandUsageRecord | undefined,
  harnessKind: string,
  projectId: string,
  commandName: string,
  now = Date.now(),
): CommandUsageRecord {
  const elapsed = prev ? Math.max(0, now - prev.lastUsedAt) : 0;
  const decayed = prev
    ? prev.frecency * Math.pow(0.5, elapsed / FRECENCY_HALF_LIFE_MS)
    : 0;
  return {
    harnessKind,
    projectId,
    commandName,
    count: (prev?.count ?? 0) + 1,
    frecency: decayed + 1,
    lastUsedAt: now,
  };
}

export function pruneCommandUsage(
  records: CommandUsageRecord[],
  maxRecords = MAX_COMMAND_USAGE_RECORDS,
): CommandUsageRecord[] {
  if (records.length <= maxRecords) {
    return records;
  }
  return [...records]
    .sort((a, b) => b.lastUsedAt - a.lastUsedAt || b.frecency - a.frecency)
    .slice(0, maxRecords);
}

export function parseSettingsJSON(raw: string | null): Record<string, string> {
  if (!raw) return {};
  try {
    const parsed: unknown = JSON.parse(raw);
    if (
      typeof parsed !== "object" ||
      parsed === null ||
      Array.isArray(parsed)
    ) {
      return {};
    }
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed)) {
      if (typeof v === "string") {
        out[k] = v;
      }
    }
    return out;
  } catch {
    return {};
  }
}

export function parseCommandUsageJSON(
  raw: string | null,
): CommandUsageRecord[] {
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const out: CommandUsageRecord[] = [];
    for (const item of parsed) {
      if (typeof item !== "object" || item === null) continue;
      const rec = item as Record<string, unknown>;
      if (
        typeof rec.harnessKind === "string" &&
        typeof rec.projectId === "string" &&
        typeof rec.commandName === "string" &&
        typeof rec.count === "number" &&
        Number.isFinite(rec.count) &&
        typeof rec.frecency === "number" &&
        Number.isFinite(rec.frecency) &&
        typeof rec.lastUsedAt === "number" &&
        Number.isFinite(rec.lastUsedAt)
      ) {
        out.push({
          harnessKind: rec.harnessKind,
          projectId: rec.projectId,
          commandName: rec.commandName,
          count: rec.count,
          frecency: rec.frecency,
          lastUsedAt: rec.lastUsedAt,
        });
      }
    }
    return out;
  } catch {
    return [];
  }
}
