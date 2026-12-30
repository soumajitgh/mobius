import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import { api } from "@/lib/api-client";

export const onboardingKeys = {
  all: ["onboarding"] as const,
  state: () => [...onboardingKeys.all, "state"] as const,
};

export function onboardingStateQueryOptions(enabled: boolean = true) {
  return queryOptions({
    queryKey: onboardingKeys.state(),
    queryFn: ({ signal }) => api.onboarding.getState({ signal }),
    enabled,
    staleTime: 10_000,
  });
}

export function useCompleteOnboardingMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: () => api.onboarding.complete(),
    onSuccess: (updated) => {
      qc.setQueryData(onboardingKeys.state(), updated);
    },
  });
}
