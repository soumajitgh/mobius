import { createMobiusApiClient, isApiError, type Account } from "@mobius/api";
import Constants from "expo-constants";
import { modelName } from "expo-device";
import { Platform } from "react-native";
import { URL } from "react-native-url-polyfill";

import type { PairedSession } from "./storage";

export type { Account };

const REQUEST_TIMEOUT_MS = 8_000;

export function mobileClientHeaders(): Record<string, string> {
  const version = Constants.expoConfig?.version ?? "1.0.0";
  return {
    "X-Client-Platform": `mobile-${Platform.OS}`,
    "X-Client-Version": version,
  };
}

export class AuthRevokedError extends Error {
  constructor(message = "Your session has expired. Please pair again.") {
    super(message);
    this.name = "AuthRevokedError";
  }
}

/**
 * Normalizes a user-entered or QR-provided server address into an HTTP/HTTPS
 * origin (no trailing slash or path).
 */
export function normalizeServerUrl(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) {
    throw new Error("Enter your mobius server URL.");
  }

  let candidate = trimmed;
  if (!/^https?:\/\//i.test(candidate)) {
    const looksLocal =
      /^(localhost|127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|\[::1\])/i.test(
        candidate,
      );
    candidate = (looksLocal ? "http://" : "https://") + candidate;
  }

  let parsed: URL;
  try {
    parsed = new URL(candidate);
  } catch {
    throw new Error(
      "Invalid server URL. Example: http://192.168.1.10:8080 or https://mobius.example.com",
    );
  }

  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new Error("Server URL must start with http:// or https://.");
  }

  if (!parsed.hostname) {
    throw new Error("Enter a valid server hostname or IP address.");
  }

  return parsed.origin;
}

/**
 * Parses a QR payload or deep link of the form:
 * mobius://pair?url=http%3A%2F%2F192.168.1.10%3A8080&code=ABCD-EFGH
 */
export function parsePairingPayload(
  raw: string,
): { serverUrl: string; code: string } | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;

  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== "mobius:") return null;
    const hostOrPath = `${parsed.hostname}${parsed.pathname}`.replace(
      /^\/+|\/+$/g,
      "",
    );
    if (hostOrPath !== "pair") return null;

    const urlParam = parsed.searchParams.get("url");
    const codeParam = parsed.searchParams.get("code");
    if (!urlParam || !codeParam) return null;

    const serverUrl = normalizeServerUrl(urlParam);
    const cleanedCode = codeParam.trim().toUpperCase();
    if (cleanedCode.replace(/[^A-Z0-9]/g, "").length < 6) {
      return null;
    }

    return { serverUrl, code: cleanedCode };
  } catch {
    return null;
  }
}

function createAuthClient(
  serverUrl: string,
  tokens?: { accessToken: string; refreshToken: string },
) {
  return createMobiusApiClient({
    baseUrl: serverUrl,
    clientHeaders: mobileClientHeaders(),
    initialTokens: tokens ?? null,
    timeoutMs: REQUEST_TIMEOUT_MS,
  });
}

async function reportDeviceModelBestEffort(
  serverUrl: string,
  accessToken: string,
  refreshToken: string,
  signal?: AbortSignal,
): Promise<void> {
  const model = modelName?.trim();
  if (!model) return;
  try {
    const client = createAuthClient(serverUrl, { accessToken, refreshToken });
    await client.auth.updateCurrentSession({ model }, { signal });
  } catch {
    // Device model reporting is best-effort.
  }
}

async function fetchAccount(
  serverUrl: string,
  accessToken: string,
  refreshToken: string,
  signal?: AbortSignal,
): Promise<Account> {
  const client = createAuthClient(serverUrl, { accessToken, refreshToken });
  try {
    const account = await client.account.get({ signal });
    void reportDeviceModelBestEffort(serverUrl, accessToken, refreshToken);
    return account;
  } catch (error) {
    if (isApiError(error)) {
      if (error.status === 401 || error.status === 403) {
        throw new AuthRevokedError();
      }
      if (error.isTimeout) {
        throw new Error(
          "The server did not respond in time. Check the URL and network.",
        );
      }
      if (error.isNetworkError) {
        throw new Error(
          "Could not reach the server. Make sure your phone and server are on the same network.",
        );
      }
      throw new Error(`Could not verify account (HTTP ${error.status}).`);
    }
    throw error;
  }
}

export async function pairWithCode(
  rawServerUrl: string,
  rawCode: string,
  signal?: AbortSignal,
): Promise<{ session: PairedSession; account: Account }> {
  const serverUrl = normalizeServerUrl(rawServerUrl);
  const code = rawCode.trim();
  if (!code) {
    throw new Error("Enter the pairing code shown in your dashboard.");
  }

  const client = createAuthClient(serverUrl);
  let tokens;
  try {
    tokens = await client.auth.exchangePairingCode({ code }, { signal });
  } catch (error) {
    if (isApiError(error)) {
      if (error.isTimeout) {
        throw new Error(
          "The server did not respond in time. Check the URL and network.",
        );
      }
      if (error.isNetworkError) {
        throw new Error(
          "Could not reach the server. Make sure your phone and server are on the same network.",
        );
      }
      if (error.status === 401) {
        throw new Error(
          "Pairing code is invalid or expired. Refresh the QR code in your dashboard and try again.",
        );
      }
      if (error.status === 409) {
        throw new Error(
          "This mobius server has not completed initial setup yet.",
        );
      }
      if (error.status === 429) {
        throw new Error(
          "Too many pairing attempts. Wait a moment and try again.",
        );
      }
      throw new Error(`Pairing failed (HTTP ${error.status}).`);
    }
    throw error;
  }

  const account = await fetchAccount(
    serverUrl,
    tokens.access_token,
    tokens.refresh_token,
    signal,
  );

  return {
    session: {
      serverUrl,
      accessToken: tokens.access_token,
      refreshToken: tokens.refresh_token,
    },
    account,
  };
}

export async function signInWithPassword(
  rawServerUrl: string,
  rawEmail: string,
  password: string,
  signal?: AbortSignal,
): Promise<{ session: PairedSession; account: Account }> {
  const serverUrl = normalizeServerUrl(rawServerUrl);
  const email = rawEmail.trim();
  if (!email) {
    throw new Error("Enter your account email.");
  }
  if (!password) {
    throw new Error("Enter your account password.");
  }

  const client = createAuthClient(serverUrl);
  let tokens;
  try {
    tokens = await client.auth.login({ email, password }, { signal });
  } catch (error) {
    if (isApiError(error)) {
      if (error.isTimeout) {
        throw new Error(
          "The server did not respond in time. Check the URL and network.",
        );
      }
      if (error.isNetworkError) {
        throw new Error(
          "Could not reach the server. Make sure your phone and server are on the same network.",
        );
      }
      if (error.status === 401) {
        throw new Error("Invalid email or password.");
      }
      if (error.status === 409) {
        throw new Error(
          "This mobius server has not completed initial setup yet.",
        );
      }
      if (error.status === 429) {
        throw new Error(
          "Too many sign-in attempts. Wait a moment and try again.",
        );
      }
      throw new Error(`Sign-in failed (HTTP ${error.status}).`);
    }
    throw error;
  }

  const account = await fetchAccount(
    serverUrl,
    tokens.access_token,
    tokens.refresh_token,
    signal,
  );

  return {
    session: {
      serverUrl,
      accessToken: tokens.access_token,
      refreshToken: tokens.refresh_token,
    },
    account,
  };
}

export async function verifyOrRefreshSession(
  session: PairedSession,
  signal?: AbortSignal,
): Promise<{ session: PairedSession; account: Account }> {
  let latestSession = session;
  const client = createMobiusApiClient({
    baseUrl: session.serverUrl,
    clientHeaders: mobileClientHeaders(),
    initialTokens: {
      accessToken: session.accessToken,
      refreshToken: session.refreshToken,
    },
    timeoutMs: REQUEST_TIMEOUT_MS,
    onTokensRefreshed(pair) {
      latestSession = {
        serverUrl: session.serverUrl,
        accessToken: pair.access_token,
        refreshToken: pair.refresh_token,
      };
    },
    onSessionRevoked() {
      // Handled below via AuthRevokedError.
    },
  });

  try {
    const account = await client.account.get({ signal });
    void reportDeviceModelBestEffort(
      latestSession.serverUrl,
      latestSession.accessToken,
      latestSession.refreshToken,
    );
    return { session: latestSession, account };
  } catch (error) {
    if (isApiError(error) && (error.status === 401 || error.status === 403)) {
      throw new AuthRevokedError();
    }
    throw error;
  }
}

export function isDevAutolinkEnabled(): boolean {
  if (!__DEV__) return false;
  const flag =
    process.env.EXPO_PUBLIC_MOBIUS_MOBILE_DEV_AUTOLINK?.trim().toLowerCase();
  return flag === "true" || flag === "1";
}

export function resolveDevAutolinkServerUrl(): string {
  const configured = process.env.EXPO_PUBLIC_MOBIUS_MOBILE_API_URL?.trim();
  if (configured) {
    try {
      return normalizeServerUrl(configured);
    } catch {
      // Fall through to Expo host discovery.
    }
  }

  const hostUri = Constants.expoConfig?.hostUri?.trim();
  if (hostUri) {
    const host = hostUri.split(":")[0]?.trim();
    if (host) {
      return `http://${host}:8080`;
    }
  }

  return Platform.OS === "android"
    ? "http://10.0.2.2:8080"
    : "http://127.0.0.1:8080";
}

export async function devAutolink(
  rawServerUrl: string,
  signal?: AbortSignal,
): Promise<{ session: PairedSession; account: Account }> {
  const serverUrl = normalizeServerUrl(rawServerUrl);
  const client = createAuthClient(serverUrl);
  const tokens = await client.auth.devAutolink({ signal });
  const account = await fetchAccount(
    serverUrl,
    tokens.access_token,
    tokens.refresh_token,
    signal,
  );

  return {
    session: {
      serverUrl,
      accessToken: tokens.access_token,
      refreshToken: tokens.refresh_token,
    },
    account,
  };
}

export async function logoutSession(session: PairedSession): Promise<void> {
  try {
    const client = createAuthClient(session.serverUrl, {
      accessToken: session.accessToken,
      refreshToken: session.refreshToken,
    });
    await client.auth.logout();
  } catch {
    // Best-effort revocation; local unpair still succeeds offline.
  }
}
