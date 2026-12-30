import { api } from "@/lib/api-client";
import type {
  Account,
  InstanceStatus,
  LoginInput,
  RecoveryResetInput,
  RecoveryTicket,
  SetupInput,
  TokenPair,
} from "./types";

export async function getOnboardingStatus(
  signal?: AbortSignal,
): Promise<InstanceStatus> {
  return api.auth.onboardingStatus({ signal });
}

export async function bootstrapAccount(input: SetupInput): Promise<Account> {
  return api.auth.completeOnboarding(input);
}

export async function signInWithPassword(
  input: LoginInput,
): Promise<TokenPair> {
  return api.auth.signIn(input);
}

export async function logoutSession(): Promise<void> {
  return api.auth.logout();
}

export async function getAccount(signal?: AbortSignal): Promise<Account> {
  return api.account.get({ signal });
}

export async function verifyRecoveryToken(
  secretToken: string,
): Promise<RecoveryTicket> {
  return api.auth.verifyRecoveryToken({ secret_token: secretToken });
}

export async function resetRecoveryPassword(
  input: RecoveryResetInput,
): Promise<void> {
  return api.auth.resetPassword(input);
}
