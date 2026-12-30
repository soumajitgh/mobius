import type { AxiosInstance } from "axios";
import type {
  Device,
  DeviceKind,
  DeviceList,
  RequestOptions,
} from "../types.js";

export type DeviceFilter = "all" | DeviceKind;

export interface DevicesEndpoints {
  list: (
    params?: RequestOptions & { filter?: DeviceFilter },
  ) => Promise<DeviceList>;
  rename: (deviceId: string, name: string) => Promise<Device>;
  unpair: (deviceId: string) => Promise<void>;
}

export function createDevicesEndpoints(http: AxiosInstance): DevicesEndpoints {
  return {
    async list(params) {
      const { data } = await http.get<DeviceList>("/api/v1/devices", {
        params: {
          filter:
            params?.filter && params.filter !== "all"
              ? params.filter
              : undefined,
        },
        signal: params?.signal,
      });
      return data;
    },
    async rename(deviceId, name) {
      const { data } = await http.patch<Device>(
        `/api/v1/devices/${encodeURIComponent(deviceId)}`,
        { name },
      );
      return data;
    },
    async unpair(deviceId) {
      await http.delete(`/api/v1/devices/${encodeURIComponent(deviceId)}`);
    },
  };
}
