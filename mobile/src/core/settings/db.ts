import * as SQLite from "expo-sqlite";
import { Platform } from "react-native";

const DB_NAME = "mobius.db";
const FRECENCY_HALF_LIFE_MS = 7 * 24 * 60 * 60 * 1000;

export type CommandUsageRecord = {
  harnessKind: string;
  projectId: string;
  commandName: string;
  count: number;
  frecency: number;
  lastUsedAt: number;
};

let dbPromise: Promise<SQLite.SQLiteDatabase | null> | null = null;
const memoryStore = new Map<string, string>();
const memoryCommandUsage = new Map<string, CommandUsageRecord>();

async function openDB(): Promise<SQLite.SQLiteDatabase | null> {
  if (Platform.OS === "web") {
    return null;
  }
  if (!dbPromise) {
    dbPromise = (async () => {
      try {
        const db = await SQLite.openDatabaseAsync(DB_NAME);
        await db.execAsync(`
          PRAGMA journal_mode = WAL;
          CREATE TABLE IF NOT EXISTS app_settings (
            key TEXT PRIMARY KEY NOT NULL,
            value TEXT NOT NULL,
            updated_at INTEGER NOT NULL
          );
          CREATE TABLE IF NOT EXISTS command_usage (
            harness_kind TEXT NOT NULL,
            project_id TEXT NOT NULL,
            command_name TEXT NOT NULL,
            count INTEGER NOT NULL DEFAULT 0,
            frecency REAL NOT NULL DEFAULT 0,
            last_used_at INTEGER NOT NULL DEFAULT 0,
            PRIMARY KEY (harness_kind, project_id, command_name)
          );
        `);
        return db;
      } catch {
        return null;
      }
    })();
  }
  return dbPromise;
}

export async function loadAllSettings(): Promise<Record<string, string>> {
  const db = await openDB();
  if (!db) {
    return Object.fromEntries(memoryStore.entries());
  }
  const rows = await db.getAllAsync<{ key: string; value: string }>(
    "SELECT key, value FROM app_settings",
  );
  const out: Record<string, string> = {};
  for (const row of rows) {
    out[row.key] = row.value;
  }
  return out;
}

export async function saveSetting(key: string, value: string): Promise<void> {
  memoryStore.set(key, value);
  const db = await openDB();
  if (!db) return;
  await db.runAsync(
    `INSERT INTO app_settings (key, value, updated_at)
     VALUES (?, ?, ?)
     ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
    key,
    value,
    Date.now(),
  );
}

export async function clearAllSettings(): Promise<void> {
  memoryStore.clear();
  const db = await openDB();
  if (!db) return;
  await db.runAsync("DELETE FROM app_settings");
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
  const db = await openDB();
  if (!db) {
    return Array.from(memoryCommandUsage.values()).filter(
      (r) => r.harnessKind === harnessKind,
    );
  }
  const rows = await db.getAllAsync<{
    harness_kind: string;
    project_id: string;
    command_name: string;
    count: number;
    frecency: number;
    last_used_at: number;
  }>(
    `SELECT harness_kind, project_id, command_name, count, frecency, last_used_at
     FROM command_usage WHERE harness_kind = ?`,
    harnessKind,
  );
  return rows.map((r) => ({
    harnessKind: r.harness_kind,
    projectId: r.project_id,
    commandName: r.command_name,
    count: r.count,
    frecency: r.frecency,
    lastUsedAt: r.last_used_at,
  }));
}

export async function recordCommandUsage(
  harnessKind: string,
  projectId: string,
  commandName: string,
  now = Date.now(),
): Promise<CommandUsageRecord> {
  const key = commandUsageKey(harnessKind, projectId, commandName);
  const db = await openDB();
  let prev = memoryCommandUsage.get(key);
  if (db) {
    const row = await db.getFirstAsync<{
      count: number;
      frecency: number;
      last_used_at: number;
    }>(
      `SELECT count, frecency, last_used_at FROM command_usage
       WHERE harness_kind = ? AND project_id = ? AND command_name = ?`,
      harnessKind,
      projectId,
      commandName,
    );
    if (row) {
      prev = {
        harnessKind,
        projectId,
        commandName,
        count: row.count,
        frecency: row.frecency,
        lastUsedAt: row.last_used_at,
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
    await db.runAsync(
      `INSERT INTO command_usage (harness_kind, project_id, command_name, count, frecency, last_used_at)
       VALUES (?, ?, ?, ?, ?, ?)
       ON CONFLICT(harness_kind, project_id, command_name)
       DO UPDATE SET count = excluded.count, frecency = excluded.frecency, last_used_at = excluded.last_used_at`,
      next.harnessKind,
      next.projectId,
      next.commandName,
      next.count,
      next.frecency,
      next.lastUsedAt,
    );
  }
  return next;
}
