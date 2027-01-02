import { isApiError, type UpdateAccountInput } from "@mobius/api";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { useAuth } from "@/core/auth/auth-context";
import { useApiClient } from "@/core/providers/api-provider";

export type { UpdateAccountInput };

export type GitSource = {
  id: string;
  provider: string;
  connectionId?: string;
  name: string;
  connected: boolean;
  default: boolean;
  login?: string;
  host?: string;
};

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
    queryFn: async ({ signal }): Promise<{ sources: GitSource[] }> => {
      const [providers, connections] = await Promise.all([
        api.providers.list({ category: "git", signal }),
        api.providers.listConnections({ category: "git", signal }),
      ]);
      const connectedByProvider = new Set(
        connections.items.map((c) => c.provider_id),
      );
      const sources: GitSource[] = [
        ...connections.items.map((conn) => ({
          id: conn.id,
          provider: conn.provider_id,
          connectionId: conn.id,
          name: conn.name,
          connected: true,
          default: Boolean(conn.git?.is_default),
          login: conn.git?.login,
          host: conn.git?.host,
        })),
        ...providers.items
          .filter((p) => !connectedByProvider.has(p.id))
          .map((p) => ({
            id: p.id,
            provider: p.id,
            name: p.name,
            connected: false,
            default: false,
            host: p.default_host,
          })),
      ];
      return { sources };
    },
    staleTime: 60_000,
  });
}

export function useSetDefaultGitProvider() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (connectionId: string) =>
      api.account.updatePreferences({
        default_git_connection_id: connectionId,
      }),
    onSuccess: () =>
      cache.invalidateQueries({ queryKey: settingsKeys.gitSources }),
  });
}

/** Messages for the validation codes PATCH /account returns per field. */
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
