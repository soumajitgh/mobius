import type {
  CreateProviderConnectionInput,
  HarnessList,
  LLMAuthSession,
  Provider,
  ProviderConnection,
  SessionHarness,
  StartLLMAuthSessionInput,
  UpdateProviderConnectionInput,
} from "@mobius/api";
import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import { toast } from "sonner";
import { api, isApiError } from "@/lib/api-client";

export interface CategoryConnectionsData {
  providers: Provider[];
  connections: ProviderConnection[];
}

export function isSubscriptionProvider(provider: Provider): boolean {
  return provider.auth_methods.includes("subscription");
}

export const connectionsKeys = {
  all: ["connections"] as const,
  git: () => [...connectionsKeys.all, "git"] as const,
  llm: () => [...connectionsKeys.all, "llm"] as const,
  harnesses: () => [...connectionsKeys.all, "harnesses"] as const,
  llmAuthSession: (provider: string, sessionId: string) =>
    [...connectionsKeys.all, "llm-auth", provider, sessionId] as const,
};

export function gitConnectionsQueryOptions() {
  return queryOptions({
    queryKey: connectionsKeys.git(),
    queryFn: async ({ signal }): Promise<CategoryConnectionsData> => {
      const [providers, connections] = await Promise.all([
        api.providers.list({ category: "git", signal }),
        api.providers.listConnections({ category: "git", signal }),
      ]);
      return {
        providers: providers.items,
        connections: connections.items,
      };
    },
    staleTime: 15_000,
  });
}

export function llmConnectionsQueryOptions() {
  return queryOptions({
    queryKey: connectionsKeys.llm(),
    queryFn: async ({ signal }): Promise<CategoryConnectionsData> => {
      const [providers, connections] = await Promise.all([
        api.providers.list({ category: "llm", signal }),
        api.providers.listConnections({ category: "llm", signal }),
      ]);
      return {
        providers: providers.items,
        connections: connections.items,
      };
    },
    staleTime: 15_000,
  });
}

export function harnessesQueryOptions() {
  return queryOptions({
    queryKey: connectionsKeys.harnesses(),
    queryFn: ({ signal }) => api.harnesses.list({ signal }),
    staleTime: 10_000,
    refetchInterval: (query) => {
      const data = query.state.data as HarnessList | undefined;
      return data?.items.some((h) => h.updating) ? 2_000 : false;
    },
    refetchIntervalInBackground: false,
  });
}

export function llmAuthSessionQueryOptions(
  provider: string,
  sessionId: string | null,
) {
  return queryOptions({
    queryKey: connectionsKeys.llmAuthSession(provider, sessionId ?? ""),
    queryFn: ({ signal }) =>
      api.providers.getAuthSession(provider, sessionId!, { signal }),
    enabled: Boolean(provider && sessionId),
    staleTime: 0,
    refetchInterval: (query) => {
      const data = query.state.data as LLMAuthSession | undefined;
      if (!data) return 1_500;
      return data.status === "pending" ||
        data.status === "awaiting_code" ||
        data.status === "completing"
        ? 1_500
        : false;
    },
  });
}

export function useUpsertGitConnectionMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      provider,
      connectionId,
      body,
    }: {
      provider: string;
      connectionId?: string;
      body: CreateProviderConnectionInput;
    }) =>
      connectionId
        ? api.providers.updateConnection(provider, connectionId, {
            token: body.token,
            name: body.name,
          })
        : api.providers.createConnection(provider, body),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: connectionsKeys.git() });
      void qc.invalidateQueries({ queryKey: ["onboarding"] });
    },
  });
}

export function useSetDefaultGitMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      provider,
      connectionId,
    }: {
      provider: string;
      connectionId: string;
    }) =>
      api.providers.updateConnection(provider, connectionId, {
        is_default: true,
      }),
    onSuccess: (updated) => {
      toast.success(`${updated.name} set as default Git provider.`);
      void qc.invalidateQueries({ queryKey: connectionsKeys.git() });
    },
    onError: (error) => {
      toast.error(
        isApiError(error)
          ? error.message
          : "Could not update default Git provider.",
      );
    },
  });
}

export function useDisconnectGitMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      provider,
      connectionId,
    }: {
      provider: string;
      connectionId: string;
    }) => api.providers.deleteConnection(provider, connectionId),
    onSuccess: () => {
      toast.success("Git provider disconnected.");
      void qc.invalidateQueries({ queryKey: connectionsKeys.git() });
      void qc.invalidateQueries({ queryKey: ["onboarding"] });
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not disconnect provider.",
      );
    },
  });
}

export function useCreateLLMConnectionMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      provider,
      body,
    }: {
      provider: string;
      body: CreateProviderConnectionInput;
    }) => api.providers.createConnection(provider, body),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: connectionsKeys.llm() });
      void qc.invalidateQueries({ queryKey: ["onboarding"] });
    },
  });
}

export function useUpdateLLMConnectionMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      provider,
      connectionId,
      body,
    }: {
      provider: string;
      connectionId: string;
      body: UpdateProviderConnectionInput;
    }) => api.providers.updateConnection(provider, connectionId, body),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: connectionsKeys.llm() });
    },
  });
}

export function useDeleteLLMConnectionMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      provider,
      connectionId,
    }: {
      provider: string;
      connectionId: string;
    }) => api.providers.deleteConnection(provider, connectionId),
    onSuccess: () => {
      toast.success("Provider connection removed.");
      void qc.invalidateQueries({ queryKey: connectionsKeys.llm() });
      void qc.invalidateQueries({ queryKey: ["onboarding"] });
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not remove connection.",
      );
    },
  });
}

export function useSignOutLLMConnectionMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      provider,
      connectionId,
    }: {
      provider: string;
      connectionId: string;
    }) => api.providers.signOutConnection(provider, connectionId),
    onSuccess: () => {
      toast.success("Signed out of subscription.");
      void qc.invalidateQueries({ queryKey: connectionsKeys.llm() });
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not sign out of provider.",
      );
    },
  });
}

export function useStartLLMAuthSessionMutation() {
  return useMutation({
    mutationFn: ({
      provider,
      body,
    }: {
      provider: string;
      body?: StartLLMAuthSessionInput;
    }) => api.providers.startAuthSession(provider, body),
  });
}

export function useSubmitLLMAuthCodeMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      provider,
      sessionId,
      code,
    }: {
      provider: string;
      sessionId: string;
      code: string;
    }) => api.providers.submitAuthCode(provider, sessionId, code),
    onSuccess: (updated) => {
      qc.setQueryData(
        connectionsKeys.llmAuthSession(updated.provider_id, updated.id),
        updated,
      );
    },
  });
}

export function useCancelLLMAuthSessionMutation() {
  return useMutation({
    mutationFn: ({
      provider,
      sessionId,
    }: {
      provider: string;
      sessionId: string;
    }) => api.providers.cancelAuthSession(provider, sessionId),
  });
}

export function useSetDefaultHarnessMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (kind: SessionHarness) =>
      api.account.updatePreferences({ default_harness: kind }),
    onSuccess: () => {
      toast.success("Default harness updated.");
      void qc.invalidateQueries({ queryKey: connectionsKeys.harnesses() });
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not update default harness.",
      );
    },
  });
}

export function useTriggerHarnessUpdateMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (kind: SessionHarness) => api.harnesses.triggerUpdate(kind),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: connectionsKeys.harnesses() });
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not start harness update.",
      );
    },
  });
}

export function useRevertHarnessMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (kind: SessionHarness) => api.harnesses.rollback(kind),
    onSuccess: (updated) => {
      toast.success(`${updated.name} switched to ${updated.version}.`);
      void qc.invalidateQueries({ queryKey: connectionsKeys.harnesses() });
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not switch harness version.",
      );
    },
  });
}

export function useToggleHarnessAutoUpdateMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({
      kind,
      autoUpdate,
    }: {
      kind: SessionHarness;
      autoUpdate: boolean;
    }) => api.harnesses.updateSettings(kind, { auto_update: autoUpdate }),
    onSuccess: (updated) => {
      toast.success(
        updated.auto_update
          ? `Automatic updates enabled for ${updated.name}.`
          : `Automatic updates paused for ${updated.name}.`,
      );
      void qc.invalidateQueries({ queryKey: connectionsKeys.harnesses() });
    },
    onError: (error) => {
      toast.error(
        isApiError(error)
          ? error.message
          : "Could not update automatic update setting.",
      );
    },
  });
}
