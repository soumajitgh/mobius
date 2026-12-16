import { and, eq } from "drizzle-orm";

import { appSettings, commandUsage, getDatabase } from "@/core/db";

const FRECENCY_HALF_LIFE_MS = 7 * 24 * 60 * 60 * 1000;

export type CommandUsageRecord = {
  harnessKind: string;
  projectId: string;
  commandName: string;
  count: number;
  frecency: number;
  lastUsedAt: number;
};

const memoryStore = new Map<string, string>();
const memoryCommandUsage = new Map<string, CommandUsageRecord>();

export async function loadAllSettings(): Promise<Record<string, string>> {
  const db = await getDatabase();
  if (!db) {
    return Object.fromEntries(memoryStore.entries());
  }
  const rows = await db
    .select({ key: appSettings.key, value: appSettings.value })
    .from(appSettings);
  const out: Record<string, string> = {};
  for (const row of rows) {
    out[row.key] = row.value;
  }
  return out;
}

export async function saveSetting(key: string, value: string): Promise<void> {
  memoryStore.set(key, value);
  const db = await getDatabase();
  if (!db) return;
  const now = Date.now();
  await db
    .insert(appSettings)
    .values({ key, value, updatedAt: now })
    .onConflictDoUpdate({
      target: appSettings.key,
      set: { value, updatedAt: now },
    });
}

export async function clearAllSettings(): Promise<void> {
  memoryStore.clear();
  const db = await getDatabase();
  if (!db) return;
  await db.delete(appSettings);
}

function commandUsageKey(
  harnessKind: string,
  projectId: string,
  commandName: string,
): string {
  return `${harnessKind}\0${projectId}\0${commandName}`;
}

export async function loadCommandUsage(
  harnessKind: string,
): Promise<CommandUsageRecord[]> {
  const db = await getDatabase();
  if (!db) {
    return Array.from(memoryCommandUsage.values()).filter(
      (r) => r.harnessKind === harnessKind,
    );
  }
  return db
    .select({
      harnessKind: commandUsage.harnessKind,
      projectId: commandUsage.projectId,
      commandName: commandUsage.commandName,
      count: commandUsage.count,
      frecency: commandUsage.frecency,
      lastUsedAt: commandUsage.lastUsedAt,
    })
    .from(commandUsage)
    .where(eq(commandUsage.harnessKind, harnessKind));
}

export async function recordCommandUsage(
  harnessKind: string,
  projectId: string,
  commandName: string,
  now = Date.now(),
): Promise<CommandUsageRecord> {
  const key = commandUsageKey(harnessKind, projectId, commandName);
  const db = await getDatabase();
  let prev = memoryCommandUsage.get(key);
  if (db) {
    const [row] = await db
      .select({
        count: commandUsage.count,
        frecency: commandUsage.frecency,
        lastUsedAt: commandUsage.lastUsedAt,
      })
      .from(commandUsage)
      .where(
        and(
          eq(commandUsage.harnessKind, harnessKind),
          eq(commandUsage.projectId, projectId),
          eq(commandUsage.commandName, commandName),
        ),
      )
      .limit(1);
    if (row) {
      prev = {
        harnessKind,
        projectId,
        commandName,
        count: row.count,
        frecency: row.frecency,
        lastUsedAt: row.lastUsedAt,
      };
    }
  }
  const elapsed = prev ? Math.max(0, now - prev.lastUsedAt) : 0;
  const decayed = prev
    ? prev.frecency * Math.pow(0.5, elapsed / FRECENCY_HALF_LIFE_MS)
    : 0;
  const next: CommandUsageRecord = {
    harnessKind,
    projectId,
    commandName,
    count: (prev?.count ?? 0) + 1,
    frecency: decayed + 1,
    lastUsedAt: now,
  };
  memoryCommandUsage.set(key, next);
  if (db) {
    await db
      .insert(commandUsage)
      .values({
        harnessKind: next.harnessKind,
        projectId: next.projectId,
        commandName: next.commandName,
        count: next.count,
        frecency: next.frecency,
        lastUsedAt: next.lastUsedAt,
      })
      .onConflictDoUpdate({
        target: [
          commandUsage.harnessKind,
          commandUsage.projectId,
          commandUsage.commandName,
        ],
        set: {
          count: next.count,
          frecency: next.frecency,
          lastUsedAt: next.lastUsedAt,
        },
      });
  }
  return next;
}
