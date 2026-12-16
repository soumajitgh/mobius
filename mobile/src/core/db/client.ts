import { drizzle, type ExpoSQLiteDatabase } from "drizzle-orm/expo-sqlite";
import { migrate } from "drizzle-orm/expo-sqlite/migrator";
import * as SQLite from "expo-sqlite";
import { Platform } from "react-native";

import migrations from "../../../drizzle/migrations";
import * as schema from "./schema";

const DB_NAME = "mobius.db";

export type MobiusDB = ExpoSQLiteDatabase<typeof schema> & {
  $client: SQLite.SQLiteDatabase;
};

let dbPromise: Promise<MobiusDB | null> | null = null;

/**
 * Opens the local SQLite database with Expo SQLite, wraps it with Drizzle ORM,
 * and applies any pending Drizzle migrations. Returns null on web or if SQLite
 * cannot be opened so callers can fall back to in-memory storage.
 */
export async function getDatabase(): Promise<MobiusDB | null> {
  if (Platform.OS === "web") {
    return null;
  }
  if (!dbPromise) {
    dbPromise = (async () => {
      try {
        const sqlite = await SQLite.openDatabaseAsync(DB_NAME, {
          enableChangeListener: true,
        });
        await sqlite.execAsync("PRAGMA journal_mode = WAL;");
        const db = drizzle(sqlite, { schema });
        await migrate(db, migrations);
        return db;
      } catch {
        return null;
      }
    })();
  }
  return dbPromise;
}
