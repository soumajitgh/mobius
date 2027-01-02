import { useState } from "react";
import type { Provider, ProviderConnection } from "@mobius/api";
import { useQuery } from "@tanstack/react-query";
import { Link, Navigate } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { IdentityLayout } from "@/features/auth";
import {
  GitConnectForm,
  gitConnectionsQueryOptions,
  GitProviderLogo,
} from "@/features/connections";
import { onboardingStateQueryOptions } from "../queries";

const GIT_DOCS_URL =
  "https://mobius.soumajit.dev/docs/guides/connect-git-provider";

export function GitOnboardingPage() {
  const stateQuery = useQuery(onboardingStateQueryOptions());
  const gitQuery = useQuery(gitConnectionsQueryOptions());
  const [selectedId, setSelectedId] = useState<string | null>(null);

  if (stateQuery.data?.completed) {
    return <Navigate to="/" replace />;
  }

  const providers = gitQuery.data?.providers ?? [];
  const connections = gitQuery.data?.connections ?? [];
  const connectionByProvider = new Map<string, ProviderConnection>();
  for (const conn of connections) {
    if (!connectionByProvider.has(conn.provider_id)) {
      connectionByProvider.set(conn.provider_id, conn);
    }
  }

  const connected =
    (stateQuery.data?.steps.git.connected_count ?? 0) > 0 ||
    connections.length > 0;
  const selected: Provider | undefined = selectedId
    ? providers.find((p) => p.id === selectedId && p.available)
    : undefined;
  const selectedConn = selected
    ? connectionByProvider.get(selected.id)
    : undefined;

  if (selected) {
    return (
      <IdentityLayout onboardingStep={2}>
        <div className="grid gap-5">
          <div className="grid justify-items-center gap-3 text-center">
            <span className="grid size-12 place-items-center rounded-xl border border-border bg-card">
              <GitProviderLogo providerId={selected.id} className="size-6" />
            </span>
            <h1 className="text-2xl font-semibold tracking-tight text-balance">
              Connect {selected.name}
            </h1>
          </div>

          <GitConnectForm
            key={selected.id}
            provider={selected}
            connectionId={selectedConn?.id}
            initialHost={selectedConn?.git?.host}
            onSuccess={() => {
              toast.success(`${selected.name} connected.`);
              setSelectedId(null);
            }}
          />

          <button
            type="button"
            onClick={() => setSelectedId(null)}
            className="cursor-pointer text-center text-sm text-foreground hover:underline"
          >
            Back to providers
          </button>
        </div>
      </IdentityLayout>
    );
  }

  return (
    <IdentityLayout onboardingStep={2}>
      <div className="grid gap-5">
        <h1 className="text-center text-2xl font-semibold tracking-tight text-balance">
          Set up a Git connection
        </h1>

        {stateQuery.isPending || gitQuery.isPending ? (
          <div className="grid gap-3">
            <div className="h-12 animate-pulse rounded-[0.65rem] bg-card" />
            <div className="h-12 animate-pulse rounded-[0.65rem] bg-card" />
          </div>
        ) : providers.length === 0 ? (
          <p className="text-center text-sm text-muted-foreground">
            Providers are unavailable on this server.
          </p>
        ) : (
          <ul className="grid gap-3" aria-label="Git providers">
            {providers.map((provider) => {
              const conn = connectionByProvider.get(provider.id);
              const warning = Boolean(conn?.warning);
              const managed = Boolean(conn?.managed);
              const login = conn?.git?.login;
              const statusLabel = conn?.status_label || conn?.status;
              const interactive =
                provider.available &&
                (!provider.connected || (warning && !managed));
              const content = (
                <>
                  <span className="grid size-7 shrink-0 place-items-center">
                    <GitProviderLogo providerId={provider.id} />
                  </span>
                  <span className="min-w-0 flex-1 truncate text-left text-sm font-medium">
                    {provider.name}
                    {login ? (
                      <span className="ml-1.5 font-normal text-muted-foreground">
                        @{login}
                      </span>
                    ) : null}
                  </span>
                  {!provider.available ? (
                    <span className="text-xs font-normal text-muted-foreground">
                      Coming soon
                    </span>
                  ) : warning ? (
                    <Badge variant="destructive">
                      {statusLabel || "Attention"}
                    </Badge>
                  ) : provider.connected ? (
                    <Badge variant="secondary">
                      {statusLabel || "Connected"}
                    </Badge>
                  ) : null}
                  {interactive ? (
                    <ChevronRight
                      className="size-[18px] shrink-0 text-muted-foreground"
                      aria-hidden="true"
                    />
                  ) : null}
                </>
              );

              return (
                <li key={provider.id}>
                  {interactive ? (
                    <button
                      type="button"
                      onClick={() => setSelectedId(provider.id)}
                      className="flex h-12 w-full cursor-pointer items-center gap-3 rounded-[0.65rem] border border-border bg-card px-3.5 text-foreground transition-colors hover:border-primary/50 hover:bg-muted focus-visible:outline-2 focus-visible:outline-ring"
                    >
                      {content}
                    </button>
                  ) : (
                    <div
                      data-unavailable={!provider.available || undefined}
                      className="flex h-12 w-full items-center gap-3 rounded-[0.65rem] border border-border bg-card/70 px-3.5 text-foreground data-[unavailable]:opacity-55"
                    >
                      {content}
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        )}

        {connected ? (
          <Button
            asChild
            className="h-11 w-full rounded-[0.65rem] bg-foreground text-base font-medium text-background hover:bg-[#dadade]"
          >
            <Link to="/onboarding/llm">Continue</Link>
          </Button>
        ) : (
          <Link
            to="/onboarding/llm"
            className="justify-self-center text-sm text-muted-foreground transition-colors hover:text-foreground hover:underline"
          >
            Skip for now
          </Link>
        )}

        <a
          href={GIT_DOCS_URL}
          target="_blank"
          rel="noopener noreferrer"
          className="justify-self-center text-sm text-foreground underline underline-offset-4 hover:opacity-85"
        >
          Read the docs
        </a>
      </div>
    </IdentityLayout>
  );
}
