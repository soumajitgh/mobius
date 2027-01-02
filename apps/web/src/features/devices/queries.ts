import type { Device, DeviceFilter, DeviceList } from "@mobius/api";
import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import { toast } from "sonner";
import { api, isApiError } from "@/lib/api-client";

const DEVICES_POLL_INTERVAL_MS = 10_000;

export const devicesKeys = {
  all: ["devices"] as const,
  lists: () => [...devicesKeys.all, "list"] as const,
  list: (filter: DeviceFilter) => [...devicesKeys.lists(), filter] as const,
  pairingCode: () => [...devicesKeys.all, "pairing-code"] as const,
};

export function devicesQueryOptions(
  filter: DeviceFilter = "all",
  paused: boolean = false,
) {
  return queryOptions({
    queryKey: devicesKeys.list(filter),
    queryFn: ({ signal }) => api.auth.listSessions({ filter, signal }),
    staleTime: 5_000,
    refetchInterval: paused ? false : DEVICES_POLL_INTERVAL_MS,
    refetchIntervalInBackground: false,
  });
}

export function pairingCodeQueryOptions(enabled: boolean = true) {
  return queryOptions({
    queryKey: devicesKeys.pairingCode(),
    queryFn: ({ signal }) =>
      api.auth.issuePairingCode({ rotate: false }, { signal }),
    enabled,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
    retry: false,
  });
}

export function useRotatePairingCodeMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: () => api.auth.issuePairingCode({ rotate: true }),
    onSuccess: (next) => {
      qc.setQueryData(devicesKeys.pairingCode(), next);
    },
    onError: (error) => {
      toast.error(
        isApiError(error)
          ? error.message
          : "Could not refresh the pairing code.",
      );
    },
  });
}

export function useRenameDeviceMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: ({ deviceId, name }: { deviceId: string; name: string }) =>
      api.auth.renameSession(deviceId, name),
    onSuccess: (updated: Device) => {
      qc.setQueriesData<DeviceList>({ queryKey: devicesKeys.lists() }, (old) =>
        old
          ? {
              ...old,
              items: old.items.map((device) =>
                device.id === updated.id ? updated : device,
              ),
            }
          : old,
      );
      toast.success("Device name updated.");
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not rename device.",
      );
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: devicesKeys.lists() });
    },
  });
}

export function useUnpairDeviceMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (deviceId: string) => api.auth.revokeSession(deviceId),
    onSuccess: (_data, deviceId) => {
      qc.setQueriesData<DeviceList>({ queryKey: devicesKeys.lists() }, (old) =>
        old
          ? {
              ...old,
              items: old.items.filter((device) => device.id !== deviceId),
            }
          : old,
      );
    },
    onError: (error) => {
      toast.error(
        isApiError(error) ? error.message : "Could not unpair device.",
      );
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: devicesKeys.lists() });
    },
  });
}
