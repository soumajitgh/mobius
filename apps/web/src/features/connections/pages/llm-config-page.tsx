import { useState } from "react";
import type {
  HarnessStatus,
  Provider,
  ProviderConnection,
  SessionHarness,
} from "@mobius/api";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  ArrowLeft,
  ChevronRight,
  KeyRound,
  LogOut,
  MoreVertical,
  Pause,
  Play,
  RefreshCw,
  RotateCcw,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { AdminPage, useAdminShell } from "@/features/navigation";
import { formatRelativeTime } from "@/lib/format";
import { LLMApiKeyForm } from "../components/llm-connect-form";
import { LLMOAuthFlow } from "../components/llm-oauth-flow";
import { LLMProviderLogo } from "../components/provider-logo";
import {
  harnessesQueryOptions,
  isSubscriptionProvider,
  llmConnectionsQueryOptions,
  useDeleteLLMConnectionMutation,
  useRevertHarnessMutation,
  useSetDefaultHarnessMutation,
  useSignOutLLMConnectionMutation,
  useToggleHarnessAutoUpdateMutation,
  useTriggerHarnessUpdateMutation,
} from "../queries";

function harnessDetails(h: HarnessStatus): string {
  const parts: string[] = [];
  if (h.bundled) parts.push("Bundled with sandbox image");
  if (h.auto_update) parts.push("Automatic updates on");
  else parts.push("Automatic updates off");
  if (h.checked_at) {
    parts.push(`Checked ${formatRelativeTime(h.checked_at)}`);
  }
  return parts.join(" · ");
}

function harnessNotice(h: HarnessStatus): string | null {
  if (h.rejected && h.latest && h.rejected === h.latest) {
    return `Version ${h.latest} failed verification and was skipped.`;
  }
  if (h.newer && h.latest) {
    return `Version ${h.latest} is available.`;
  }
  return null;
}

export function LLMConfigPage() {
  const { openConfirm } = useAdminShell();
  const llmQuery = useQuery(llmConnectionsQueryOptions());
  const harnessesQuery = useQuery(harnessesQueryOptions());

  const deleteConn = useDeleteLLMConnectionMutation();
  const signOutConn = useSignOutLLMConnectionMutation();
  const setDefaultHarness = useSetDefaultHarnessMutation();
  const triggerUpdate = useTriggerHarnessUpdateMutation();
  const revertHarness = useRevertHarnessMutation();
  const toggleAutoUpdate = useToggleHarnessAutoUpdateMutation();

  const [modal, setModal] = useState<
    | { kind: "connect"; provider: Provider }
    | { kind: "replace"; provider: Provider; conn: ProviderConnection }
    | {
        kind: "reconnect";
        provider: Provider;
        conn: ProviderConnection;
      }
    | null
  >(null);

  const providers = llmQuery.data?.providers ?? [];
  const connections = llmQuery.data?.connections ?? [];

  const subscriptionConnections = connections.filter(
    (c) => c.auth_method === "subscription",
  );
  const apiKeyConnections = connections.filter(
    (c) => c.auth_method === "api_key",
  );

  const subscriptionCatalog = providers.filter(isSubscriptionProvider);
  const apiKeyCatalog = providers.filter((p) => !isSubscriptionProvider(p));

  const harnesses = harnessesQuery.data?.items ?? [];
  const defaultHarness = harnessesQuery.data?.default_harness;

  function findProvider(id: string): Provider | undefined {
    return providers.find((p) => p.id === id);
  }

  function handleRemoveConnection(conn: ProviderConnection) {
    openConfirm({
      title: `Remove ${conn.name}`,
      description: `Remove ${conn.name}? Sessions using its models will need another provider before their next turn.`,
      confirmLabel: "Remove",
      variant: "destructive",
      onConfirm: async () => {
        await deleteConn.mutateAsync({
          provider: conn.provider_id,
          connectionId: conn.id,
        });
      },
    });
  }

  function handleSignOut(conn: ProviderConnection) {
    openConfirm({
      title: `Sign out of ${conn.name}`,
      description: `Sign out of ${conn.name}? You can reconnect this subscription later.`,
      confirmLabel: "Sign out",
      variant: "destructive",
      onConfirm: async () => {
        await signOutConn.mutateAsync({
          provider: conn.provider_id,
          connectionId: conn.id,
        });
      },
    });
  }

  function handleRevertHarness(h: HarnessStatus) {
    if (!h.previous) return;
    openConfirm({
      title: `Revert ${h.name}`,
      description: `Switch ${h.name} back to ${h.previous}? Automatic updates will skip ${h.version}.`,
      confirmLabel: `Use ${h.previous}`,
      variant: "default",
      onConfirm: async () => {
        await revertHarness.mutateAsync(h.id);
      },
    });
  }

  const backAction = (
    <Link
      to="/settings"
      className="inline-flex items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
    >
      <ArrowLeft className="size-4" aria-hidden="true" />
      Settings
    </Link>
  );

  function renderConnectionGroup(
    title: string,
    items: ProviderConnection[],
    catalog: Provider[],
  ) {
    return (
      <section className="grid gap-3">
        <h2 className="text-base font-semibold tracking-tight">{title}</h2>

        {items.length > 0 ? (
          <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
            {items.map((conn) => {
              const catalogItem = findProvider(conn.provider_id);
              const providerName = catalogItem?.name ?? conn.provider_id;
              return (
                <li key={conn.id} className="flex items-start gap-3.5 p-4">
                  <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-secondary">
                    <LLMProviderLogo
                      providerId={conn.provider_id}
                      name={providerName}
                    />
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <h3 className="truncate text-sm font-medium text-foreground">
                        {conn.name}
                      </h3>
                      {conn.managed ? (
                        <Badge variant="outline">Environment</Badge>
                      ) : null}
                      <Badge
                        variant={conn.warning ? "destructive" : "secondary"}
                      >
                        {conn.status_label || conn.status}
                      </Badge>
                    </div>
                    <p className="mt-0.5 text-xs text-muted-foreground">
                      {providerName}
                    </p>
                  </div>

                  {!conn.managed ? (
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <button
                          type="button"
                          aria-label={`Actions for ${conn.name}`}
                          className="grid size-8 shrink-0 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
                        >
                          <MoreVertical className="size-4" aria-hidden="true" />
                        </button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end" className="w-48">
                        {conn.auth_method === "api_key" && catalogItem ? (
                          <DropdownMenuItem
                            onSelect={() =>
                              setModal({
                                kind: "replace",
                                provider: catalogItem,
                                conn,
                              })
                            }
                          >
                            <KeyRound className="size-4" aria-hidden="true" />
                            Replace key
                          </DropdownMenuItem>
                        ) : null}
                        {conn.auth_method === "subscription" &&
                        catalogItem?.available ? (
                          <DropdownMenuItem
                            onSelect={() =>
                              setModal({
                                kind: "reconnect",
                                provider: catalogItem,
                                conn,
                              })
                            }
                          >
                            <RefreshCw className="size-4" aria-hidden="true" />
                            Reconnect
                          </DropdownMenuItem>
                        ) : null}
                        {conn.auth_method === "subscription" &&
                        !conn.llm?.needs_sign_in ? (
                          <DropdownMenuItem
                            onSelect={() => handleSignOut(conn)}
                          >
                            <LogOut className="size-4" aria-hidden="true" />
                            Sign out
                          </DropdownMenuItem>
                        ) : null}
                        <DropdownMenuItem
                          variant="destructive"
                          onSelect={() => handleRemoveConnection(conn)}
                        >
                          <Trash2 className="size-4" aria-hidden="true" />
                          Remove
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  ) : null}
                </li>
              );
            })}
          </ul>
        ) : null}

        <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
          {catalog.map((provider) => (
            <li key={provider.id}>
              {provider.available ? (
                <button
                  type="button"
                  onClick={() => setModal({ kind: "connect", provider })}
                  className="flex w-full cursor-pointer items-center gap-3.5 px-4 py-3.5 text-left transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
                >
                  <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-secondary">
                    <LLMProviderLogo
                      providerId={provider.id}
                      name={provider.name}
                    />
                  </span>
                  <span className="min-w-0 flex-1 text-sm font-medium text-foreground">
                    Connect {provider.name}
                  </span>
                  <ChevronRight
                    className="size-4 shrink-0 text-muted-foreground"
                    aria-hidden="true"
                  />
                </button>
              ) : (
                <div className="flex items-center gap-3.5 px-4 py-3.5 opacity-60">
                  <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-secondary">
                    <LLMProviderLogo
                      providerId={provider.id}
                      name={provider.name}
                    />
                  </span>
                  <span className="min-w-0 flex-1 text-sm font-medium text-foreground">
                    {provider.name}
                  </span>
                  <span className="text-xs text-muted-foreground">
                    {provider.capabilities.local_only
                      ? "Available on localhost only"
                      : "Unavailable"}
                  </span>
                </div>
              )}
            </li>
          ))}
        </ul>
      </section>
    );
  }

  return (
    <AdminPage title="LLM configuration" width="narrow" actions={backAction}>
      {llmQuery.isPending ? (
        <div className="grid gap-4">
          <div className="h-24 animate-pulse rounded-xl border border-border bg-card" />
          <div className="h-24 animate-pulse rounded-xl border border-border bg-card" />
        </div>
      ) : llmQuery.isError ? (
        <div className="rounded-xl border border-destructive/40 bg-card p-5 text-sm text-destructive">
          LLM configuration is unavailable on this server.
        </div>
      ) : (
        <div className="grid gap-8">
          {renderConnectionGroup(
            "Subscriptions",
            subscriptionConnections,
            subscriptionCatalog,
          )}
          {renderConnectionGroup("API keys", apiKeyConnections, apiKeyCatalog)}

          {/* Default Harness */}
          {harnesses.length > 0 && defaultHarness ? (
            <section
              aria-labelledby="default-harness-title"
              className="grid gap-3 border-t border-border pt-6"
            >
              <div className="flex flex-wrap items-center justify-between gap-4 rounded-xl border border-border bg-card p-4">
                <div className="grid gap-0.5">
                  <h2
                    id="default-harness-title"
                    className="text-sm font-medium text-foreground"
                  >
                    Default harness
                  </h2>
                  <p className="text-xs text-muted-foreground">
                    New sessions use this coding harness unless overridden.
                  </p>
                </div>
                <Select
                  value={defaultHarness}
                  disabled={setDefaultHarness.isPending}
                  onValueChange={(value) =>
                    setDefaultHarness.mutate(value as SessionHarness)
                  }
                >
                  <SelectTrigger className="w-48" aria-label="Default harness">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {harnesses.map((h) => (
                      <SelectItem key={h.id} value={h.id}>
                        {h.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </section>
          ) : null}

          {/* Harness Versions */}
          {harnesses.length > 0 ? (
            <section
              aria-labelledby="harness-versions-title"
              className="grid gap-3 border-t border-border pt-6"
            >
              <div>
                <h2
                  id="harness-versions-title"
                  className="text-base font-semibold tracking-tight"
                >
                  Harness versions
                </h2>
                <p className="mt-1 text-sm text-muted-foreground">
                  Mobius tests each new version before sessions use it. Running
                  sessions keep their version until their harness restarts.
                </p>
              </div>

              <ul
                aria-label="Harness versions"
                className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card"
              >
                {harnesses.map((h) => {
                  const notice = harnessNotice(h);
                  return (
                    <li key={h.id} className="flex items-start gap-3.5 p-4">
                      <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-secondary">
                        <LLMProviderLogo providerId={h.id} name={h.name} />
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <h3 className="truncate text-sm font-medium text-foreground">
                            {h.name}
                          </h3>
                          {h.version ? (
                            <Badge variant="secondary">{h.version}</Badge>
                          ) : null}
                          {h.updating ? (
                            <Badge variant="outline" role="status">
                              Updating…
                            </Badge>
                          ) : null}
                        </div>
                        <p className="mt-1 text-xs text-muted-foreground">
                          {harnessDetails(h)}
                        </p>
                        {notice ? (
                          <p className="mt-0.5 text-xs text-muted-foreground">
                            {notice}
                          </p>
                        ) : null}
                        {h.error ? (
                          <p className="mt-0.5 text-xs break-words text-destructive">
                            {h.error}
                          </p>
                        ) : null}
                      </div>

                      {!h.updating ? (
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <button
                              type="button"
                              aria-label={`Actions for ${h.name}`}
                              className="grid size-8 shrink-0 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
                            >
                              <MoreVertical
                                className="size-4"
                                aria-hidden="true"
                              />
                            </button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end" className="w-56">
                            <DropdownMenuItem
                              onSelect={() => triggerUpdate.mutate(h.id)}
                            >
                              <RefreshCw
                                className="size-4"
                                aria-hidden="true"
                              />
                              Update now
                            </DropdownMenuItem>
                            {h.can_revert && h.previous ? (
                              <DropdownMenuItem
                                onSelect={() => handleRevertHarness(h)}
                              >
                                <RotateCcw
                                  className="size-4"
                                  aria-hidden="true"
                                />
                                Use previous version ({h.previous})
                              </DropdownMenuItem>
                            ) : null}
                            <DropdownMenuItem
                              onSelect={() =>
                                toggleAutoUpdate.mutate({
                                  kind: h.id,
                                  autoUpdate: !h.auto_update,
                                })
                              }
                            >
                              {h.auto_update ? (
                                <>
                                  <Pause
                                    className="size-4"
                                    aria-hidden="true"
                                  />
                                  Turn off automatic updates
                                </>
                              ) : (
                                <>
                                  <Play className="size-4" aria-hidden="true" />
                                  Turn on automatic updates
                                </>
                              )}
                            </DropdownMenuItem>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      ) : null}
                    </li>
                  );
                })}
              </ul>
            </section>
          ) : null}
        </div>
      )}

      <Dialog
        open={Boolean(modal)}
        onOpenChange={(open) => {
          if (!open) setModal(null);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>
              {modal?.kind === "replace"
                ? `Replace ${modal.conn.name} key`
                : modal?.kind === "reconnect"
                  ? `Reconnect ${modal.conn.name}`
                  : modal
                    ? `Connect ${modal.provider.name}`
                    : ""}
            </DialogTitle>
          </DialogHeader>
          {modal ? (
            isSubscriptionProvider(modal.provider) ? (
              <LLMOAuthFlow
                key={`${modal.kind}-${modal.provider.id}-${modal.kind !== "connect" ? modal.conn.id : "new"}`}
                provider={modal.provider}
                connectionId={
                  modal.kind === "reconnect" ? modal.conn.id : undefined
                }
                name={modal.kind === "reconnect" ? modal.conn.name : undefined}
                onCancel={() => setModal(null)}
                onSuccess={() => {
                  toast.success(`${modal.provider.name} connected.`);
                  setModal(null);
                }}
              />
            ) : (
              <LLMApiKeyForm
                key={`${modal.kind}-${modal.provider.id}-${modal.kind === "replace" ? modal.conn.id : "new"}`}
                provider={modal.provider}
                connectionId={
                  modal.kind === "replace" ? modal.conn.id : undefined
                }
                initialName={
                  modal.kind === "replace"
                    ? modal.conn.name
                    : modal.provider.name
                }
                showNameField
                onCancel={() => setModal(null)}
                onSuccess={() => {
                  toast.success(
                    modal.kind === "replace"
                      ? `${modal.conn.name} key replaced.`
                      : `${modal.provider.name} connected.`,
                  );
                  setModal(null);
                }}
              />
            )
          ) : null}
        </DialogContent>
      </Dialog>
    </AdminPage>
  );
}
