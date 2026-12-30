import type { UpdateAccountInput } from "@mobius/api";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { authKeys, useAuthStore } from "@/features/auth";
import { api } from "@/lib/api-client";

export function useUpdateAccountMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (body: UpdateAccountInput) => api.account.update(body),
    onSuccess: (updated) => {
      useAuthStore.getState().setAccount(updated);
      qc.setQueryData(authKeys.account(), updated);
    },
  });
}
