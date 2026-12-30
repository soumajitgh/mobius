import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import {
  bootstrapAccount,
  getAccount,
  getOnboardingStatus,
  logoutSession,
  resetRecoveryPassword,
  signInWithPassword,
  verifyRecoveryToken,
} from "./api";
import { useAuthStore } from "./auth-store";
import type { LoginInput, SetupInput } from "./types";

export const authKeys = {
  all: ["auth"] as const,
  onboardingStatus: () => [...authKeys.all, "onboarding-status"] as const,
  account: () => [...authKeys.all, "account"] as const,
};

export function onboardingStatusQueryOptions() {
  return queryOptions({
    queryKey: authKeys.onboardingStatus(),
    queryFn: ({ signal }) => getOnboardingStatus(signal),
    staleTime: 60_000,
  });
}

export function accountQueryOptions(enabled: boolean) {
  return queryOptions({
    queryKey: authKeys.account(),
    queryFn: async ({ signal }) => {
      const account = await getAccount(signal);
      useAuthStore.getState().setAccount(account);
      return account;
    },
    enabled,
    staleTime: 60_000,
  });
}

export function useSignInMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: async (input: LoginInput) => {
      const tokens = await signInWithPassword(input);
      useAuthStore.getState().setTokens(tokens);
      try {
        const account = await getAccount();
        useAuthStore.getState().setSession(tokens, account);
        return { tokens, account };
      } catch (err) {
        useAuthStore.getState().clearSession();
        throw err;
      }
    },
    onSuccess: ({ account }) => {
      qc.setQueryData(authKeys.account(), account);
      qc.setQueryData(authKeys.onboardingStatus(), { initialized: true });
    },
  });
}

export function useOnboardingMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: async (input: SetupInput) => {
      const created = await bootstrapAccount(input);
      const tokens = await signInWithPassword({
        email: input.email,
        password: input.password,
      });
      useAuthStore.getState().setSession(tokens, created);
      return { tokens, account: created };
    },
    onSuccess: ({ account }) => {
      qc.setQueryData(authKeys.account(), account);
      qc.setQueryData(authKeys.onboardingStatus(), { initialized: true });
    },
  });
}

export function useLogoutMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: async () => {
      try {
        await logoutSession();
      } finally {
        useAuthStore.getState().clearSession();
      }
    },
    onSettled: () => {
      qc.removeQueries({ queryKey: authKeys.account() });
      qc.clear();
    },
  });
}

export function useVerifyRecoveryTokenMutation() {
  return useMutation({
    mutationFn: (secretToken: string) => verifyRecoveryToken(secretToken),
  });
}

export function useResetRecoveryPasswordMutation() {
  return useMutation({
    mutationFn: (input: { password: string; confirmation: string }) =>
      resetRecoveryPassword(input.password, input.confirmation),
  });
}
