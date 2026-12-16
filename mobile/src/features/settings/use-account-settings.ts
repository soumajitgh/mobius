import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { useApiClient } from "@/core/providers/api-provider";
import { isApiError, type components } from "@/core/api";
import { useAuth } from "@/core/auth/auth-context";

export type GitSource = components["schemas"]["GitSource"];
export type UpdateAccountInput = components["schemas"]["UpdateAccountInput"];

export const settingsKeys = {
  account: ["account"] as const,
  gitSources: ["git", "sources"] as const,
};

/** Returns a short sentence for a failed settings request. */
export function settingsErrorMessage(error: unknown, fallback: string) {
  return isApiError(error) ? error.message : fallback;
}

/** The signed-in account, starting from the copy verified at pairing. */
export function useAccount() {
  const api = useApiClient();
  const { account } = useAuth();
  return useQuery({
    queryKey: settingsKeys.account,
    queryFn: ({ signal }) => api.account.get({ signal }),
    placeholderData: account ?? undefined,
    staleTime: 60_000,
  });
}

export function useUpdateAccount() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (body: UpdateAccountInput) => api.account.update(body),
    onSuccess: () =>
      cache.invalidateQueries({ queryKey: settingsKeys.account }),
  });
}

export function useGitSources() {
  const api = useApiClient();
  return useQuery({
    queryKey: settingsKeys.gitSources,
    queryFn: ({ signal }) => api.git.sources({ signal }),
    staleTime: 60_000,
  });
}

export function useSetDefaultGitProvider() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (provider: string) => api.git.setDefault(provider),
    onSuccess: () =>
      cache.invalidateQueries({ queryKey: settingsKeys.gitSources }),
  });
}

/** Messages for the validation codes PATCH /auth/me returns per field. */
const fieldMessages: Record<string, string> = {
  email: "Enter a valid email address.",
  max: "This is too long.",
  nocontrol: "Remove line breaks and control characters.",
};

export function fieldError(error: unknown, field: string): string | undefined {
  if (!isApiError(error)) return undefined;
  const code = error.fields?.[field];
  return code ? (fieldMessages[code] ?? "Check this value.") : undefined;
}
