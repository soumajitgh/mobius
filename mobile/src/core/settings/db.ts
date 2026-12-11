import * as SQLite from "expo-sqlite";
import { Platform } from "react-native";

const DB_NAME = "mobius.db";

let dbPromise: Promise<SQLite.SQLiteDatabase | null> | null = null;
const memoryStore = new Map<string, string>();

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
