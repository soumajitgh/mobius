import { useState } from "react";
import type { Device, DeviceFilter } from "@mobius/api";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { ChevronRight, Plus } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useAuthStore } from "@/features/auth";
import { AdminPage, useAdminShell } from "@/features/navigation";
import { DeviceDetailDialog } from "../components/device-detail-dialog";
import { DeviceMockup } from "../components/device-mockup";
import { PairDevicePanel } from "../components/pair-device-panel";
import { deviceKindLabel, formatDeviceLastSeen } from "../format";
import {
  devicesQueryOptions,
  useRenameDeviceMutation,
  useUnpairDeviceMutation,
} from "../queries";

const FILTER_TABS: { value: DeviceFilter; label: string }[] = [
  { value: "all", label: "All" },
  { value: "mobile", label: "Mobile" },
  { value: "web", label: "Web" },
];

interface DevicesPageProps {
  filter: DeviceFilter;
}

export function DevicesPage({ filter }: DevicesPageProps) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { openConfirm } = useAdminShell();

  const [pairOpen, setPairOpen] = useState(false);
  const [selectedDeviceId, setSelectedDeviceId] = useState<string | null>(null);

  const pollingPaused = pairOpen || selectedDeviceId !== null;
  const devicesQuery = useQuery(devicesQueryOptions(filter, pollingPaused));
  const renameMutation = useRenameDeviceMutation();
  const unpairMutation = useUnpairDeviceMutation();

  const devices = devicesQuery.data?.devices ?? [];
  const selectedDevice =
    selectedDeviceId !== null
      ? (devices.find((d) => d.id === selectedDeviceId) ?? null)
      : null;

  async function handleRename(deviceId: string, name: string) {
    await renameMutation.mutateAsync({ deviceId, name });
  }

  function handleUnpairRequest(device: Device) {
    openConfirm({
      title: device.current ? "Sign out of this device" : "Unpair device",
      description: device.current
        ? `Sign out of “${device.name}”? You will be redirected to the sign-in page.`
        : `Unpair “${device.name}”? This device will be signed out immediately.`,
      confirmLabel: device.current ? "Sign out" : "Unpair",
      variant: "destructive",
      onConfirm: async () => {
        await unpairMutation.mutateAsync(device.id);
        setSelectedDeviceId(null);
        if (device.current) {
          useAuthStore.getState().clearSession();
          qc.clear();
          await navigate({ to: "/signin", replace: true });
          return;
        }
        toast.success("Device unpaired and signed out.");
      },
    });
  }

  const tabs = (
    <nav className="flex items-center gap-1" aria-label="Filter devices">
      {FILTER_TABS.map((tab) => {
        const active = filter === tab.value;
        return (
          <Link
            key={tab.value}
            to="/devices"
            search={tab.value === "all" ? {} : { filter: tab.value }}
            aria-current={active ? "page" : undefined}
            className={cn(
              "relative flex h-12 items-center px-2.5 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
              active &&
                "text-foreground after:absolute after:inset-x-1 after:bottom-0 after:h-0.5 after:bg-primary",
            )}
          >
            {tab.label}
          </Link>
        );
      })}
    </nav>
  );

  const actions = (
    <Button size="sm" onClick={() => setPairOpen(true)}>
      <Plus className="size-4" aria-hidden="true" />
      Pair a device
    </Button>
  );

  return (
    <AdminPage title="Connections" width="wide" tabs={tabs} actions={actions}>
      {devicesQuery.isPending ? (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
          {Array.from({ length: 4 }).map((_, i) => (
            <div
              key={i}
              className="h-56 animate-pulse rounded-2xl border border-border bg-card"
            />
          ))}
        </div>
      ) : devicesQuery.isError ? (
        <div className="rounded-2xl border border-destructive/40 bg-card p-6 text-sm text-destructive">
          Could not load connected devices.{" "}
          <button
            type="button"
            onClick={() => void devicesQuery.refetch()}
            className="cursor-pointer underline underline-offset-4"
          >
            Try again
          </button>
        </div>
      ) : devices.length === 0 ? (
        <div className="grid justify-items-center gap-2 rounded-2xl border border-dashed border-border bg-card/40 px-6 py-12 text-center">
          <h2 className="text-sm font-medium text-foreground">
            {filter === "mobile"
              ? "No mobile devices paired"
              : filter === "web"
                ? "No web sessions"
                : "No connected devices"}
          </h2>
          <p className="max-w-sm text-sm text-muted-foreground">
            {filter === "mobile"
              ? "Select Pair a device to show the QR code."
              : filter === "web"
                ? "Browser sessions signed in to this dashboard appear here."
                : "Pair the Mobius mobile app or sign in from a browser to see active devices here."}
          </p>
        </div>
      ) : (
        <ul
          aria-label="Connected devices"
          className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4"
        >
          {devices.map((device) => (
            <li key={device.id} className="min-w-0">
              <button
                type="button"
                onClick={() => setSelectedDeviceId(device.id)}
                className="group flex w-full cursor-pointer flex-col gap-4 rounded-2xl border border-border bg-card p-4 text-left transition-colors outline-none hover:border-primary/50 hover:bg-card/80 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                <span className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>{deviceKindLabel(device.kind)}</span>
                  {device.current ? (
                    <span className="font-medium text-foreground">
                      This device
                    </span>
                  ) : null}
                </span>

                <DeviceMockup kind={device.kind} />

                <span className="flex items-center justify-between gap-3">
                  <span className="min-w-0">
                    <span
                      className="block truncate text-sm font-semibold text-foreground transition-colors group-hover:text-primary"
                      title={device.name}
                    >
                      {device.name}
                    </span>
                    <span className="mt-1 flex items-center gap-1.5 text-xs text-muted-foreground">
                      <span
                        aria-hidden="true"
                        className={cn(
                          "inline-block size-1.5 shrink-0 rounded-full",
                          device.status === "active" && "bg-status-ready",
                          device.status === "recent" && "bg-status-building",
                          device.status === "idle" && "bg-muted-foreground/60",
                        )}
                      />
                      <span className="truncate">
                        {formatDeviceLastSeen(device)}
                      </span>
                    </span>
                  </span>
                  <ChevronRight
                    className="size-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-foreground"
                    aria-hidden="true"
                  />
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}

      <Dialog open={pairOpen} onOpenChange={setPairOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>Pair a device</DialogTitle>
          </DialogHeader>
          <PairDevicePanel variant="dialog" enabled={pairOpen} />
        </DialogContent>
      </Dialog>

      <DeviceDetailDialog
        device={selectedDevice}
        renamePending={renameMutation.isPending}
        onOpenChange={(open) => {
          if (!open) setSelectedDeviceId(null);
        }}
        onRename={handleRename}
        onUnpairRequest={handleUnpairRequest}
      />
    </AdminPage>
  );
}
