import { useState } from "react";
import type { Provider, ProviderConnection } from "@mobius/api";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  ArrowLeft,
  ChevronRight,
  KeyRound,
  MoreVertical,
  Star,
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
import { AdminPage, useAdminShell } from "@/features/navigation";
import { GitConnectForm } from "../components/git-connect-form";
import { GitProviderLogo } from "../components/provider-logo";
import {
  gitConnectionsQueryOptions,
  useDisconnectGitMutation,
  useSetDefaultGitMutation,
} from "../queries";

export function GitProvidersPage() {
  const { openConfirm } = useAdminShell();
  const gitQuery = useQuery(gitConnectionsQueryOptions());
  const setDefaultMutation = useSetDefaultGitMutation();
  const disconnectMutation = useDisconnectGitMutation();

  const [connecting, setConnecting] = useState<{
    provider: Provider;
    replacing?: ProviderConnection;
  } | null>(null);

  const providers = gitQuery.data?.providers ?? [];
  const connections = gitQuery.data?.connections ?? [];
  const connectedIds = new Set(connections.map((c) => c.provider_id));
  const availableProviders = providers.filter(
    (p) => p.capabilities.multiple_connections || !connectedIds.has(p.id),
  );

  function openReplace(conn: ProviderConnection) {
    const item = providers.find((p) => p.id === conn.provider_id);
    if (!item) return;
    setConnecting({ provider: item, replacing: conn });
  }

  function handleDisconnect(conn: ProviderConnection) {
    openConfirm({
      title: `Disconnect ${conn.name}`,
      description: `Disconnect ${conn.name}? Private repositories and pull request actions for this host will stop working until you reconnect.`,
      confirmLabel: "Disconnect",
      variant: "destructive",
      onConfirm: async () => {
        await disconnectMutation.mutateAsync({
          provider: conn.provider_id,
          connectionId: conn.id,
        });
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

  return (
    <AdminPage title="Git providers" width="narrow" actions={backAction}>
      {gitQuery.isPending ? (
        <div className="grid gap-3">
          <div className="h-20 animate-pulse rounded-xl border border-border bg-card" />
          <div className="h-20 animate-pulse rounded-xl border border-border bg-card" />
        </div>
      ) : gitQuery.isError ? (
        <div className="rounded-xl border border-destructive/40 bg-card p-5 text-sm text-destructive">
          Git providers are unavailable on this server.
        </div>
      ) : (
        <div className="grid gap-8">
          <section aria-labelledby="git-connected-title" className="grid gap-3">
            <div>
              <h2
                id="git-connected-title"
                className="text-base font-semibold tracking-tight"
              >
                Connected hosts
              </h2>
              <p className="mt-1 text-sm text-muted-foreground">
                Clone private repositories and open pull requests directly from
                session sandboxes.
              </p>
            </div>

            {connections.length === 0 ? (
              <div className="rounded-xl border border-dashed border-border bg-card/40 px-5 py-8 text-center text-sm text-muted-foreground">
                No Git providers connected yet. Choose a provider below to get
                started.
              </div>
            ) : (
              <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
                {connections.map((conn) => {
                  const git = conn.git;
                  return (
                    <li key={conn.id} className="flex items-start gap-3.5 p-4">
                      <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-secondary">
                        <GitProviderLogo providerId={conn.provider_id} />
                      </span>

                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <h3 className="text-sm font-medium text-foreground">
                            {conn.name}
                          </h3>
                          {git?.is_default ? (
                            <Badge variant="secondary">Default</Badge>
                          ) : null}
                          {conn.managed ? (
                            <Badge variant="outline">Environment</Badge>
                          ) : null}
                          <Badge
                            variant={conn.warning ? "destructive" : "secondary"}
                          >
                            {conn.status_label || conn.status}
                          </Badge>
                        </div>

                        <p className="mt-1 text-xs text-muted-foreground">
                          {[
                            git?.login ? `@${git.login}` : null,
                            git?.host || null,
                            git?.token_hint ? `Token ${git.token_hint}` : null,
                          ]
                            .filter(Boolean)
                            .join(" · ") || "Connected"}
                        </p>

                        {git?.problem ? (
                          <p className="mt-1 text-xs text-destructive">
                            {git.problem}
                          </p>
                        ) : null}
                        {conn.managed && git?.environment_variable ? (
                          <p className="mt-1 font-mono text-xs text-muted-foreground">
                            Managed by {git.environment_variable}
                          </p>
                        ) : null}
                      </div>

                      {!conn.managed ? (
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <button
                              type="button"
                              aria-label={`Actions for ${conn.name}`}
                              className="grid size-8 shrink-0 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
                            >
                              <MoreVertical
                                className="size-4"
                                aria-hidden="true"
                              />
                            </button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end" className="w-48">
                            {!git?.is_default ? (
                              <DropdownMenuItem
                                onSelect={() =>
                                  setDefaultMutation.mutate({
                                    provider: conn.provider_id,
                                    connectionId: conn.id,
                                  })
                                }
                              >
                                <Star className="size-4" aria-hidden="true" />
                                Set as default
                              </DropdownMenuItem>
                            ) : null}
                            <DropdownMenuItem
                              onSelect={() => openReplace(conn)}
                            >
                              <KeyRound className="size-4" aria-hidden="true" />
                              Replace token
                            </DropdownMenuItem>
                            <DropdownMenuItem
                              variant="destructive"
                              onSelect={() => handleDisconnect(conn)}
                            >
                              <Trash2 className="size-4" aria-hidden="true" />
                              Disconnect
                            </DropdownMenuItem>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      ) : null}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          {availableProviders.length > 0 ? (
            <section aria-labelledby="git-add-title" className="grid gap-3">
              <h2
                id="git-add-title"
                className="text-base font-semibold tracking-tight"
              >
                Add a provider
              </h2>
              <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
                {availableProviders.map((provider) => (
                  <li key={provider.id}>
                    {provider.available ? (
                      <button
                        type="button"
                        onClick={() => setConnecting({ provider })}
                        className="flex w-full cursor-pointer items-center gap-3.5 px-4 py-3.5 text-left transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
                      >
                        <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-secondary">
                          <GitProviderLogo providerId={provider.id} />
                        </span>
                        <span className="min-w-0 flex-1 text-sm font-medium text-foreground">
                          {provider.name}
                        </span>
                        <ChevronRight
                          className="size-4 shrink-0 text-muted-foreground"
                          aria-hidden="true"
                        />
                      </button>
                    ) : (
                      <div className="flex items-center gap-3.5 px-4 py-3.5 opacity-60">
                        <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-secondary">
                          <GitProviderLogo providerId={provider.id} />
                        </span>
                        <span className="min-w-0 flex-1 text-sm font-medium text-foreground">
                          {provider.name}
                        </span>
                        <span className="text-xs text-muted-foreground">
                          Coming soon
                        </span>
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            </section>
          ) : null}
        </div>
      )}

      <Dialog
        open={Boolean(connecting)}
        onOpenChange={(open) => {
          if (!open) setConnecting(null);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>
              {connecting?.replacing
                ? `Replace ${connecting.provider.name} token`
                : `Connect ${connecting?.provider.name}`}
            </DialogTitle>
          </DialogHeader>
          {connecting ? (
            <GitConnectForm
              key={`${connecting.provider.id}-${connecting.replacing ? connecting.replacing.id : "new"}`}
              provider={connecting.provider}
              connectionId={connecting.replacing?.id}
              initialHost={connecting.replacing?.git?.host}
              submitLabel={
                connecting.replacing ? "Replace token" : "Verify and connect"
              }
              onCancel={() => setConnecting(null)}
              onSuccess={() => {
                toast.success(
                  connecting.replacing
                    ? `${connecting.provider.name} token replaced.`
                    : `${connecting.provider.name} connected.`,
                );
                setConnecting(null);
              }}
            />
          ) : null}
        </DialogContent>
      </Dialog>
    </AdminPage>
  );
}
