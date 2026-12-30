import { apiClient } from "@/lib/api-client";
import { env } from "@/lib/env";
import type {
  Account,
  InstanceStatus,
  LoginInput,
  SetupInput,
  TokenPair,
} from "./types";

export async function getOnboardingStatus(
  signal?: AbortSignal,
): Promise<InstanceStatus> {
  const { data } = await apiClient.get<InstanceStatus>(
    "/api/v1/onboarding/status",
    { signal },
  );
  return data;
}

export async function bootstrapAccount(input: SetupInput): Promise<Account> {
  const { data } = await apiClient.post<Account>("/api/v1/onboarding", input);
  return data;
}

export async function signInWithPassword(
  input: LoginInput,
): Promise<TokenPair> {
  const { data } = await apiClient.post<TokenPair>(
    "/api/v1/auth/signin",
    input,
  );
  return data;
}

export async function logoutSession(): Promise<void> {
  await apiClient.post("/api/v1/auth/logout");
}

export async function getAccount(signal?: AbortSignal): Promise<Account> {
  const { data } = await apiClient.get<Account>("/api/v1/account", { signal });
  return data;
}

export class RecoveryError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.name = "RecoveryError";
    this.status = status;
  }
}

/**
 * Bridges password recovery to the server's /web/forgot-password endpoint until
 * a JSON /api/v1/auth/recovery endpoint is added to contract/openapi.yaml.
 */
export async function verifyRecoveryToken(secretToken: string): Promise<void> {
  const body = new URLSearchParams({ secret_token: secretToken });
  const response = await fetch(`${env.VITE_API_BASE_URL}/web/forgot-password`, {
    method: "POST",
    credentials: "include",
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
    },
    body,
  });

  if (response.status === 403) {
    throw new RecoveryError(
      403,
      "Open this page over HTTPS or on localhost to reset your password.",
    );
  }
  if (response.status === 401) {
    throw new RecoveryError(
      401,
      "Token not accepted. Check the value on your server.",
    );
  }
  if (!response.ok) {
    throw new RecoveryError(
      response.status,
      "Could not verify the server token. Try again.",
    );
  }
}

export async function resetRecoveryPassword(
  password: string,
  confirmation: string,
): Promise<void> {
  const body = new URLSearchParams({
    password,
    password_confirmation: confirmation,
  });
  const response = await fetch(`${env.VITE_API_BASE_URL}/web/forgot-password`, {
    method: "POST",
    credentials: "include",
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
    },
    body,
  });

  if (response.status === 403) {
    throw new RecoveryError(
      403,
      "Open this page over HTTPS or on localhost to reset your password.",
    );
  }
  if (response.status === 401) {
    throw new RecoveryError(401, "Verify your server token again to continue.");
  }
  if (response.status === 400) {
    throw new RecoveryError(
      400,
      "Enter 8 to 128 characters and make sure both passwords match.",
    );
  }
  if (!response.ok) {
    throw new RecoveryError(
      response.status,
      "Could not reset your password. Try again.",
    );
  }
}
