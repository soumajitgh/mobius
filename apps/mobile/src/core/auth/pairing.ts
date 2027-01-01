import Constants from "expo-constants";
import { modelName } from "expo-device";
import { Platform } from "react-native";
import { URL } from "react-native-url-polyfill";

import type { components, paths } from "@/core/api/generated";

import type { PairedSession } from "./storage";

export type Account = components["schemas"]["Account"];
type TokenPair = components["schemas"]["TokenPair"];

const pairPath = "/api/v1/auth/pair" satisfies keyof paths;
const signinPath = "/api/v1/auth/signin" satisfies keyof paths;
const refreshPath = "/api/v1/auth/refresh" satisfies keyof paths;
const mePath = "/api/v1/account" satisfies keyof paths;
const logoutPath = "/api/v1/auth/logout" satisfies keyof paths;
const devAutolinkPath = "/api/v1/auth/dev-autolink";

const REQUEST_TIMEOUT_MS = 8000;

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

async function fetchWithTimeout(
  url: string,
  init: RequestInit,
  signal?: AbortSignal,
): Promise<Response> {
  const controller = new AbortController();
  const onAbort = () => controller.abort();
  signal?.addEventListener("abort", onAbort);
  if (signal?.aborted) controller.abort();

  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, REQUEST_TIMEOUT_MS);

  try {
    return await fetch(url, { ...init, signal: controller.signal });
  } catch (error) {
    if (timedOut) {
      throw new Error(
        "The server did not respond in time. Check the URL and network.",
      );
    }
    if (error instanceof TypeError) {
      throw new Error(
        "Could not reach the server. Make sure your phone and server are on the same network.",
      );
    }
    throw error;
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener("abort", onAbort);
  }
}

function parseTokenPair(body: unknown): TokenPair {
  if (
    typeof body !== "object" ||
    body === null ||
    typeof (body as Record<string, unknown>).access_token !== "string" ||
    typeof (body as Record<string, unknown>).refresh_token !== "string"
  ) {
    throw new Error(
      "The server returned an unexpected authentication response.",
    );
  }
  const pair = body as TokenPair;
  if (!pair.access_token || !pair.refresh_token) {
    throw new Error("The server returned an empty authentication token.");
  }
  return pair;
}

async function fetchAccount(
  serverUrl: string,
  accessToken: string,
  signal?: AbortSignal,
): Promise<Account> {
  const response = await fetchWithTimeout(
    serverUrl + mePath,
    {
      method: "GET",
      headers: {
        Accept: "application/json",
        Authorization: `Bearer ${accessToken}`,
        ...(modelName && {
          "X-Mobius-Device-Model": encodeURIComponent(modelName),
        }),
      },
    },
    signal,
  );

  if (response.status === 401 || response.status === 403) {
    throw new AuthRevokedError();
  }
  if (!response.ok) {
    throw new Error(`Could not verify account (HTTP ${response.status}).`);
  }

  const data: unknown = await response.json();
  if (
    typeof data !== "object" ||
    data === null ||
    typeof (data as Record<string, unknown>).id !== "string" ||
    typeof (data as Record<string, unknown>).email !== "string"
  ) {
    throw new Error("The server returned an unexpected account response.");
  }
  return data as Account;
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

  const response = await fetchWithTimeout(
    serverUrl + pairPath,
    {
      method: "POST",
      headers: {
        Accept: "application/json",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ code }),
    },
    signal,
  );

  if (response.status === 401) {
    throw new Error(
      "Pairing code is invalid or expired. Refresh the QR code in your dashboard and try again.",
    );
  }
  if (response.status === 409) {
    throw new Error("This mobius server has not completed initial setup yet.");
  }
  if (response.status === 429) {
    throw new Error("Too many pairing attempts. Wait a moment and try again.");
  }
  if (!response.ok) {
    throw new Error(`Pairing failed (HTTP ${response.status}).`);
  }

  const tokens = parseTokenPair(await response.json());
  const account = await fetchAccount(serverUrl, tokens.access_token, signal);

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

  const response = await fetchWithTimeout(
    serverUrl + signinPath,
    {
      method: "POST",
      headers: {
        Accept: "application/json",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ email, password }),
    },
    signal,
  );

  if (response.status === 401) {
    throw new Error("Invalid email or password.");
  }
  if (response.status === 409) {
    throw new Error("This mobius server has not completed initial setup yet.");
  }
  if (response.status === 429) {
    throw new Error("Too many sign-in attempts. Wait a moment and try again.");
  }
  if (!response.ok) {
    throw new Error(`Sign-in failed (HTTP ${response.status}).`);
  }

  const tokens = parseTokenPair(await response.json());
  const account = await fetchAccount(serverUrl, tokens.access_token, signal);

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
  try {
    const account = await fetchAccount(
      session.serverUrl,
      session.accessToken,
      signal,
    );
    return { session, account };
  } catch (error) {
    if (!(error instanceof AuthRevokedError)) {
      throw error;
    }
  }

  const refreshResponse = await fetchWithTimeout(
    session.serverUrl + refreshPath,
    {
      method: "POST",
      headers: {
        Accept: "application/json",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ refresh_token: session.refreshToken }),
    },
    signal,
  );

  if (refreshResponse.status === 401 || refreshResponse.status === 403) {
    throw new AuthRevokedError();
  }
  if (!refreshResponse.ok) {
    throw new Error(`Session refresh failed (HTTP ${refreshResponse.status}).`);
  }

  const tokens = parseTokenPair(await refreshResponse.json());
  const updated: PairedSession = {
    serverUrl: session.serverUrl,
    accessToken: tokens.access_token,
    refreshToken: tokens.refresh_token,
  };
  const account = await fetchAccount(
    updated.serverUrl,
    updated.accessToken,
    signal,
  );
  return { session: updated, account };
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
  const response = await fetchWithTimeout(
    serverUrl + devAutolinkPath,
    {
      method: "POST",
      headers: {
        Accept: "application/json",
      },
    },
    signal,
  );

  if (!response.ok) {
    throw new Error(`Dev auto-link failed (HTTP ${response.status}).`);
  }

  const tokens = parseTokenPair(await response.json());
  const account = await fetchAccount(serverUrl, tokens.access_token, signal);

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
    await fetchWithTimeout(session.serverUrl + logoutPath, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${session.accessToken}`,
      },
    });
  } catch {
    // Best-effort revocation; local unpair still succeeds offline.
  }
}
