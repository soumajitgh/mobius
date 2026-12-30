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
  list: (filter: DeviceFilter) => [...devicesKeys.all, "list", filter] as const,
  pairingCode: () => [...devicesKeys.all, "pairing-code"] as const,
};

export function devicesQueryOptions(
  filter: DeviceFilter = "all",
  paused: boolean = false,
) {
  return queryOptions({
    queryKey: devicesKeys.list(filter),
    queryFn: ({ signal }) => api.devices.list({ filter, signal }),
    staleTime: 5_000,
    refetchInterval: paused ? false : DEVICES_POLL_INTERVAL_MS,
    refetchIntervalInBackground: false,
  });
}

export function pairingCodeQueryOptions(enabled: boolean = true) {
  return queryOptions({
    queryKey: devicesKeys.pairingCode(),
    queryFn: () => api.auth.issuePairingCode({ rotate: false }),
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
      api.devices.rename(deviceId, name),
    onSuccess: (updated: Device) => {
      qc.setQueriesData<DeviceList>({ queryKey: devicesKeys.all }, (old) =>
        old
          ? {
              ...old,
              devices: old.devices.map((device) =>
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
      void qc.invalidateQueries({ queryKey: devicesKeys.all });
    },
  });
}

export function useUnpairDeviceMutation() {
  const qc = useQueryClient();

  return useMutation({
    mutationFn: (deviceId: string) => api.devices.unpair(deviceId),
    onSuccess: (_data, deviceId) => {
      qc.setQueriesData<DeviceList>({ queryKey: devicesKeys.all }, (old) =>
        old
          ? {
              ...old,
              devices: old.devices.filter((device) => device.id !== deviceId),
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
      void qc.invalidateQueries({ queryKey: devicesKeys.all });
    },
  });
}
