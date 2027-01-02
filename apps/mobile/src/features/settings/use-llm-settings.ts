import type {
  LLMProfile,
  ProviderConnection,
  SessionHarness,
} from "@mobius/api";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { useApiClient } from "@/core/providers/api-provider";
import { modelKeys } from "@/features/models";

export type { LLMProfile, ProviderConnection, SessionHarness };

export const llmSettingsKeys = {
  credentials: ["agent-credentials"] as const,
  harness: ["harness", "default"] as const,
};

export { isSubscription, providerName } from "@/features/models";

/** Harness names and what each runs, as the web dashboard describes them. */
export const harnessOptions: Record<
  SessionHarness,
  { label: string; detail: string }
> = {
  opencode: {
    label: "OpenCode",
    detail:
      "All supported API key providers. Can ask before commands and edits.",
  },
  codex: {
    label: "Codex",
    detail:
      "OpenAI API key, default temperature and output limit. Runs commands and edits without asking.",
  },
  claude: {
    label: "Claude Code",
    detail:
      "Anthropic API key, default temperature and output limit. Can ask before commands and edits.",
  },
  antigravity: {
    label: "Antigravity",
    detail:
      "Antigravity subscription or Gemini API key, default temperature and output limit. Can ask before it acts.",
  },
};

export function useAgentCredentials() {
  const api = useApiClient();
  return useQuery({
    queryKey: llmSettingsKeys.credentials,
    queryFn: async ({ signal }) => {
      const result = await api.providers.listConnections({
        category: "llm",
        signal,
      });
      return result.items;
    },
    staleTime: 60_000,
  });
}

export function useSetDefaultProfile() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      api.account.updatePreferences({ default_profile_id: id }),
    onSuccess: () =>
      cache.invalidateQueries({ queryKey: modelKeys.llmProfiles() }),
  });
}

/** Reads the account's default session harness preference. */
export function useDefaultHarness() {
  const api = useApiClient();
  return useQuery({
    queryKey: llmSettingsKeys.harness,
    queryFn: async ({ signal }) => {
      const prefs = await api.account.getPreferences({ signal });
      return { harness: prefs.default_harness };
    },
    staleTime: 60_000,
  });
}

export function useSetDefaultHarness() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (kind: SessionHarness) =>
      api.account.updatePreferences({ default_harness: kind }),
    onSuccess: (_, kind) =>
      cache.setQueryData(llmSettingsKeys.harness, { harness: kind }),
  });
}
