import type { LLMProfile, LLMProfileList } from "@mobius/api";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApiClient } from "@/core/providers/api-provider";

export const modelKeys = { llmProfiles: () => ["llm-profiles"] as const };

export function useLLMProfiles() {
  const api = useApiClient();
  return useQuery({
    queryKey: modelKeys.llmProfiles(),
    queryFn: ({ signal }) => api.profiles.list({ signal }),
    staleTime: 60_000,
  });
}

export function useModelStar() {
  const api = useApiClient();
  const cache = useQueryClient();
  return useMutation({
    mutationFn: (p: LLMProfile) =>
      api.profiles.update(p.id, { starred: !p.starred }),
    onSuccess: (updated) => {
      cache.setQueryData<LLMProfileList>(
        modelKeys.llmProfiles(),
        (current) =>
          current && {
            items: current.items.map((item) =>
              item.id === updated.id ? updated : item,
            ),
          },
      );
    },
  });
}
