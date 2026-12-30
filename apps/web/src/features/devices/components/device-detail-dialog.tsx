import { useState } from "react";
import type { Device } from "@mobius/api";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { formatRelativeTime } from "@/lib/format";
import { deviceKindLabel, deviceStatusLabel } from "../format";

const MAX_DEVICE_NAME_LENGTH = 80;

function formatExpiry(iso: string): string {
  const timeMs = Date.parse(iso);
  if (!Number.isFinite(timeMs)) return "Unknown";
  const diffSec = Math.max(0, Math.floor((timeMs - Date.now()) / 1000));
  if (diffSec < 60) return "Less than a minute";
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `In ${diffMin}m`;
  const diffHours = Math.floor(diffMin / 60);
  if (diffHours < 48) return `In ${diffHours}h`;
  const diffDays = Math.floor(diffHours / 24);
  return `In ${diffDays}d`;
}

function formatExactDate(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  return date.toLocaleString(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
  });
}

function formatRequestCount(count: number): string {
  return count === 1 ? "1 req" : `${count.toLocaleString()} reqs`;
}

function RenameDeviceForm({
  device,
  pending,
  onCancel,
  onSubmit,
}: {
  device: Device;
  pending: boolean;
  onCancel: () => void;
  onSubmit: (name: string) => Promise<void>;
}) {
  const [name, setName] = useState(device.raw_name ?? "");
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = name.trim();
    if (Array.from(trimmed).length > MAX_DEVICE_NAME_LENGTH) {
      setError(
        `Device name must be ${MAX_DEVICE_NAME_LENGTH} characters or fewer.`,
      );
      return;
    }
    setError(null);
    try {
      await onSubmit(trimmed);
      onCancel();
    } catch {
      // Mutation toast handles error feedback.
    }
  }

  return (
    <form className="grid gap-5" onSubmit={(e) => void handleSubmit(e)}>
      <div className="grid gap-2">
        <Label htmlFor="device-rename-input">Name</Label>
        <Input
          id="device-rename-input"
          type="text"
          value={name}
          autoFocus
          onFocus={(event) => event.currentTarget.select()}
          onChange={(event) => setName(event.target.value)}
          maxLength={MAX_DEVICE_NAME_LENGTH}
          autoComplete="off"
          spellCheck={false}
          placeholder={device.model || device.name || "e.g. Work iPhone"}
          aria-invalid={Boolean(error)}
          disabled={pending}
        />
        <p className="text-xs text-muted-foreground">
          Leave blank to restore the auto-detected label.
        </p>
        {error ? (
          <p role="alert" className="text-xs text-destructive">
            {error}
          </p>
        ) : null}
      </div>
      <DialogFooter>
        <Button
          type="button"
          variant="ghost"
          disabled={pending}
          onClick={onCancel}
        >
          Back
        </Button>
        <Button type="submit" disabled={pending}>
          {pending ? "Saving…" : "Save"}
        </Button>
      </DialogFooter>
    </form>
  );
}

interface DeviceDetailDialogProps {
  device: Device | null;
  renamePending?: boolean;
  onOpenChange: (open: boolean) => void;
  onRename: (deviceId: string, name: string) => Promise<void>;
  onUnpairRequest: (device: Device) => void;
}

function DeviceDetailBody({
  device,
  renamePending,
  onRename,
  onUnpairRequest,
}: {
  device: Device;
  renamePending: boolean;
  onRename: (deviceId: string, name: string) => Promise<void>;
  onUnpairRequest: (device: Device) => void;
}) {
  const [renaming, setRenaming] = useState(false);
  const shortId = device.id.slice(0, 8);

  if (renaming) {
    return (
      <RenameDeviceForm
        device={device}
        pending={renamePending}
        onCancel={() => setRenaming(false)}
        onSubmit={(name) => onRename(device.id, name)}
      />
    );
  }

  return (
    <>
      <dl className="grid divide-y divide-border/60 text-sm">
        <div className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-3 py-2.5">
          <dt className="text-muted-foreground">Client</dt>
          <dd className="min-w-0 break-words" title={device.user_agent}>
            {deviceKindLabel(device.kind)} · {device.client_summary}
          </dd>
        </div>
        <div className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-3 py-2.5">
          <dt className="text-muted-foreground">Status</dt>
          <dd>{deviceStatusLabel(device.status)}</dd>
        </div>
        <div className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-3 py-2.5">
          <dt className="text-muted-foreground">IP address</dt>
          <dd className="font-mono text-xs">{device.ip_address}</dd>
        </div>
        <div className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-3 py-2.5">
          <dt className="text-muted-foreground">Last event</dt>
          <dd className="min-w-0 font-mono text-xs break-words">
            {device.last_action}
            {device.request_count > 0 ? (
              <span className="ml-1.5 font-sans text-muted-foreground">
                · {formatRequestCount(device.request_count)}
              </span>
            ) : null}
          </dd>
        </div>
        <div className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-3 py-2.5">
          <dt className="text-muted-foreground">Connected</dt>
          <dd title={formatExactDate(device.created_at)}>
            {formatRelativeTime(device.created_at)}
          </dd>
        </div>
        <div className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-3 py-2.5">
          <dt className="text-muted-foreground">Expires</dt>
          <dd title={formatExactDate(device.expires_at)}>
            {formatExpiry(device.expires_at)}
          </dd>
        </div>
        <div className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-3 py-2.5">
          <dt className="text-muted-foreground">Session</dt>
          <dd
            className="font-mono text-xs text-muted-foreground"
            title={device.id}
          >
            {shortId}
          </dd>
        </div>
      </dl>

      <DialogFooter className="flex-row justify-end gap-2">
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => setRenaming(true)}
        >
          Rename
        </Button>
        <Button
          type="button"
          variant="destructive"
          size="sm"
          onClick={() => onUnpairRequest(device)}
        >
          {device.current ? "Sign out" : "Unpair"}
        </Button>
      </DialogFooter>
    </>
  );
}

export function DeviceDetailDialog({
  device,
  renamePending = false,
  onOpenChange,
  onRename,
  onUnpairRequest,
}: DeviceDetailDialogProps) {
  return (
    <Dialog open={Boolean(device)} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="truncate pr-6">{device?.name}</DialogTitle>
        </DialogHeader>
        {device ? (
          <DeviceDetailBody
            key={device.id}
            device={device}
            renamePending={renamePending}
            onRename={onRename}
            onUnpairRequest={onUnpairRequest}
          />
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
