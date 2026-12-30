import * as SecureStore from "expo-secure-store";

import type { PairedSession } from "../paired-session";
export type { PairedSession } from "../paired-session";
const SESSION_KEY = "mobius.paired_session.v1";

let memoryFallback: string | null = null;

async function secureStoreAvailable(): Promise<boolean> {
  try {
    return await SecureStore.isAvailableAsync();
  } catch {
    return false;
  }
}

export async function loadPairedSession(): Promise<PairedSession | null> {
  try {
    const raw = (await secureStoreAvailable())
      ? await SecureStore.getItemAsync(SESSION_KEY)
      : memoryFallback;
    if (!raw) return null;

    const parsed: unknown = JSON.parse(raw);
    if (
      typeof parsed !== "object" ||
      parsed === null ||
      typeof (parsed as Record<string, unknown>).serverUrl !== "string" ||
      typeof (parsed as Record<string, unknown>).accessToken !== "string" ||
      typeof (parsed as Record<string, unknown>).refreshToken !== "string"
    ) {
      return null;
    }

    const session = parsed as PairedSession;
    if (!session.serverUrl || !session.accessToken || !session.refreshToken) {
      return null;
    }
    return session;
  } catch {
    return null;
  }
}

export async function savePairedSession(session: PairedSession): Promise<void> {
  const serialized = JSON.stringify(session);
  if (await secureStoreAvailable()) {
    await SecureStore.setItemAsync(SESSION_KEY, serialized);
  } else {
    memoryFallback = serialized;
  }
}

export async function clearPairedSession(): Promise<void> {
  if (await secureStoreAvailable()) {
    await SecureStore.deleteItemAsync(SESSION_KEY);
  }
  memoryFallback = null;
}
