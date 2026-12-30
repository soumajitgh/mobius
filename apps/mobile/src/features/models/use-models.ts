import type { components } from "@/core/api/generated";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApiClient } from "@/core/providers/api-provider";
type LLMProfile = components["schemas"]["LLMProfile"];

export const modelKeys = { llmProfiles: () => ["llm-profiles"] as const };
export function useLLMProfiles() {
  const api = useApiClient();
  return useQuery({
    queryKey: modelKeys.llmProfiles(),
    queryFn: ({ signal }) => api.llmProfiles.list({ signal }),
    staleTime: 60_000,
  });
}

export function useModelStar() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (p: LLMProfile) => api.llmProfiles.setStar(p.id, !p.starred),
    onSuccess: (_, p) => {
      cache.setQueryData<{ profiles: LLMProfile[] }>(
        modelKeys.llmProfiles(),
        (current) =>
          current && {
            profiles: current.profiles.map((item) =>
              item.id === p.id ? { ...item, starred: !p.starred } : item,
            ),
          },
      );
    },
  });
}
