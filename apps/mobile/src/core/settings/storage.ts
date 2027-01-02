import AsyncStorage from "@react-native-async-storage/async-storage";

import {
  commandUsageKey,
  nextCommandUsage,
  parseCommandUsageJSON,
  parseSettingsJSON,
  pruneCommandUsage,
  type CommandUsageRecord,
} from "./command-usage";

export type { CommandUsageRecord } from "./command-usage";

const SETTINGS_KEY = "mobius.settings.v1";
const COMMAND_USAGE_KEY = "mobius.command_usage.v1";

const memorySettings = new Map<string, string>();
const memoryCommandUsage = new Map<string, CommandUsageRecord>();

let settingsQueue: Promise<unknown> = Promise.resolve();
let usageQueue: Promise<unknown> = Promise.resolve();

function enqueue<T>(
  queue: "settings" | "usage",
  task: () => Promise<T>,
): Promise<T> {
  const prev = queue === "settings" ? settingsQueue : usageQueue;
  const run = prev.catch(() => undefined).then(task);
  if (queue === "settings") {
    settingsQueue = run;
  } else {
    usageQueue = run;
  }
  return run;
}

export async function loadAllSettings(): Promise<Record<string, string>> {
  const raw = await AsyncStorage.getItem(SETTINGS_KEY);
  const parsed = parseSettingsJSON(raw);
  memorySettings.clear();
  for (const [key, value] of Object.entries(parsed)) {
    memorySettings.set(key, value);
  }
  return parsed;
}

export async function saveSetting(key: string, value: string): Promise<void> {
  memorySettings.set(key, value);
  await enqueue("settings", async () => {
    const raw = await AsyncStorage.getItem(SETTINGS_KEY);
    const current = parseSettingsJSON(raw);
    current[key] = value;
    await AsyncStorage.setItem(SETTINGS_KEY, JSON.stringify(current));
  });
}

export async function clearAllSettings(): Promise<void> {
  memorySettings.clear();
  await enqueue("settings", async () => {
    await AsyncStorage.removeItem(SETTINGS_KEY);
  });
}

export async function loadCommandUsage(
  harnessKind: string,
): Promise<CommandUsageRecord[]> {
  try {
    const raw = await AsyncStorage.getItem(COMMAND_USAGE_KEY);
    const records = parseCommandUsageJSON(raw);
    memoryCommandUsage.clear();
    for (const rec of records) {
      memoryCommandUsage.set(
        commandUsageKey(rec.harnessKind, rec.projectId, rec.commandName),
        rec,
      );
    }
    return records.filter((r) => r.harnessKind === harnessKind);
  } catch {
    return Array.from(memoryCommandUsage.values()).filter(
      (r) => r.harnessKind === harnessKind,
    );
  }
}

export async function recordCommandUsage(
  harnessKind: string,
  projectId: string,
  commandName: string,
  now = Date.now(),
): Promise<CommandUsageRecord> {
  return enqueue("usage", async () => {
    const key = commandUsageKey(harnessKind, projectId, commandName);
    let records: CommandUsageRecord[] = [];
    let storageAvailable = true;
    try {
      const raw = await AsyncStorage.getItem(COMMAND_USAGE_KEY);
      records = parseCommandUsageJSON(raw);
    } catch {
      storageAvailable = false;
      records = Array.from(memoryCommandUsage.values());
    }

    const byKey = new Map<string, CommandUsageRecord>();
    for (const rec of records) {
      byKey.set(
        commandUsageKey(rec.harnessKind, rec.projectId, rec.commandName),
        rec,
      );
    }
    const prev = byKey.get(key) ?? memoryCommandUsage.get(key);
    const next = nextCommandUsage(
      prev,
      harnessKind,
      projectId,
      commandName,
      now,
    );
    byKey.set(key, next);
    const pruned = pruneCommandUsage(Array.from(byKey.values()));

    memoryCommandUsage.clear();
    for (const rec of pruned) {
      memoryCommandUsage.set(
        commandUsageKey(rec.harnessKind, rec.projectId, rec.commandName),
        rec,
      );
    }
    if (storageAvailable) {
      try {
        await AsyncStorage.setItem(COMMAND_USAGE_KEY, JSON.stringify(pruned));
      } catch {
        // Keep in-memory state if AsyncStorage write fails.
      }
    }
    return next;
  });
}
