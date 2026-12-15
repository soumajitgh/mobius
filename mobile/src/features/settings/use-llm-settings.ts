import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { useApiClient, type components } from "@/core/api";
import { sessionKeys } from "@/features/sessions/use-session";

export type AgentCredential = components["schemas"]["AgentCredential"];
export type LLMProfile = components["schemas"]["LLMProfile"];
export type SessionHarness = components["schemas"]["SessionHarness"];

export const llmSettingsKeys = {
  credentials: ["agent-credentials"] as const,
  harness: ["harness", "default"] as const,
};

/** Provider names as the web dashboard shows them. */
const providerNames: Record<string, string> = {
  chatgpt: "ChatGPT",
  openai: "OpenAI Platform",
  anthropic: "Anthropic",
  gemini: "Google Gemini",
  openrouter: "OpenRouter",
};

export function providerName(provider: string) {
  return providerNames[provider] ?? provider;
}

/** Harness names and what each runs, as the web dashboard describes them. */
export const harnessOptions: Record<
  SessionHarness,
  { label: string; detail: string }
> = {
  opencode: {
    label: "OpenCode",
    detail:
      "Runs API key profiles from every supported provider, and can ask before shell commands and edits.",
  },
  codex: {
    label: "Codex",
    detail:
      "Runs OpenAI API key profiles that use the model's default temperature and output limit. Runs commands and edits without asking.",
  },
  claude: {
    label: "Claude Code",
    detail:
      "Runs Anthropic API key profiles that use the model's default temperature and output limit, and can ask before shell commands and edits.",
  },
};

export function useAgentCredentials() {
  const api = useApiClient();
  return useQuery({
    queryKey: llmSettingsKeys.credentials,
    queryFn: ({ signal }) => api.agentCredentials.list({ signal }),
    staleTime: 60_000,
  });
}

export function useSetDefaultProfile() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.llmProfiles.setDefault(id),
    onSuccess: () =>
      cache.invalidateQueries({ queryKey: sessionKeys.llmProfiles() }),
  });
}

/** Servers without GET /harness/default answer 404, so the setting hides. */
export function useDefaultHarness() {
  const api = useApiClient();
  return useQuery({
    queryKey: llmSettingsKeys.harness,
    queryFn: ({ signal }) => api.harness.getDefault({ signal }),
    staleTime: 60_000,
  });
}

export function useSetDefaultHarness() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (kind: SessionHarness) => api.harness.setDefault(kind),
    onSuccess: (_, kind) =>
      cache.setQueryData(llmSettingsKeys.harness, { harness_kind: kind }),
  });
}
