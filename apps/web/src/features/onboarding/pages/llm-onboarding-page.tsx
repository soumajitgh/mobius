import { useState } from "react";
import type { Provider, ProviderConnection } from "@mobius/api";
import { useQuery } from "@tanstack/react-query";
import { Navigate, useNavigate } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { IdentityLayout } from "@/features/auth";
import {
  isSubscriptionProvider,
  LLMApiKeyForm,
  llmConnectionsQueryOptions,
  LLMOAuthFlow,
  LLMProviderLogo,
} from "@/features/connections";
import {
  onboardingStateQueryOptions,
  useCompleteOnboardingMutation,
} from "../queries";

const LLM_DOCS_URL =
  "https://mobius.soumajit.dev/docs/guides/connect-llm-provider";

export function LLMOnboardingPage() {
  const navigate = useNavigate();
  const stateQuery = useQuery(onboardingStateQueryOptions());
  const llmQuery = useQuery(llmConnectionsQueryOptions());
  const completeMutation = useCompleteOnboardingMutation();
  const [selectedId, setSelectedId] = useState<string | null>(null);

  if (stateQuery.data?.completed) {
    return <Navigate to="/" replace />;
  }

  const providers = llmQuery.data?.providers ?? [];
  const connections = llmQuery.data?.connections ?? [];
  const connectionByProvider = new Map<string, ProviderConnection>();
  for (const conn of connections) {
    if (!connectionByProvider.has(conn.provider_id)) {
      connectionByProvider.set(conn.provider_id, conn);
    }
  }

  const connected =
    (stateQuery.data?.steps.llm.connected_count ?? 0) > 0 ||
    connections.length > 0;
  const subscriptions = providers.filter(isSubscriptionProvider);
  const apiKeys = providers.filter((p) => !isSubscriptionProvider(p));
  const selected: Provider | undefined = selectedId
    ? providers.find((p) => p.id === selectedId && p.available)
    : undefined;

  async function handleFinish() {
    try {
      await completeMutation.mutateAsync();
      await navigate({ to: "/", replace: true });
    } catch {
      toast.error("Could not finish setup. Try again.");
    }
  }

  if (selected) {
    return (
      <IdentityLayout onboardingStep={3}>
        <div className="grid gap-5">
          <div className="grid justify-items-center gap-3 text-center">
            <span className="grid size-12 place-items-center rounded-xl border border-border bg-card">
              <LLMProviderLogo
                providerId={selected.id}
                name={selected.name}
                className="size-6"
              />
            </span>
            <h1 className="text-2xl font-semibold tracking-tight text-balance">
              Connect {selected.name}
            </h1>
          </div>

          {isSubscriptionProvider(selected) ? (
            <LLMOAuthFlow
              key={selected.id}
              provider={selected}
              onSuccess={() => {
                toast.success(`${selected.name} connected.`);
                setSelectedId(null);
              }}
            />
          ) : (
            <LLMApiKeyForm
              key={selected.id}
              provider={selected}
              onSuccess={() => {
                toast.success(`${selected.name} connected.`);
                setSelectedId(null);
              }}
            />
          )}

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

  function renderGroup(title: string, items: Provider[]) {
    if (items.length === 0) return null;
    return (
      <div className="grid gap-2.5">
        <h2 className="text-sm font-medium text-muted-foreground">{title}</h2>
        <ul className="grid gap-2.5" aria-label={title}>
          {items.map((provider) => {
            const conn = connectionByProvider.get(provider.id);
            const warning = Boolean(conn?.warning);
            const statusLabel = conn?.status_label || conn?.status;
            const interactive = provider.available && !provider.connected;
            const content = (
              <>
                <span className="grid size-7 shrink-0 place-items-center">
                  <LLMProviderLogo
                    providerId={provider.id}
                    name={provider.name}
                  />
                </span>
                <span className="min-w-0 flex-1 truncate text-left text-sm font-medium">
                  {provider.name}
                </span>
                {!provider.available ? (
                  <span className="text-xs font-normal text-muted-foreground">
                    {provider.capabilities.local_only
                      ? "Localhost only"
                      : "Unavailable"}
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
      </div>
    );
  }

  return (
    <IdentityLayout onboardingStep={3}>
      <div className="grid gap-5">
        <h1 className="text-center text-2xl font-semibold tracking-tight text-balance">
          Set up an LLM connection
        </h1>

        {stateQuery.isPending || llmQuery.isPending ? (
          <div className="grid gap-3">
            <div className="h-12 animate-pulse rounded-[0.65rem] bg-card" />
            <div className="h-12 animate-pulse rounded-[0.65rem] bg-card" />
          </div>
        ) : providers.length === 0 ? (
          <p className="text-center text-sm text-muted-foreground">
            Providers are unavailable on this server.
          </p>
        ) : (
          <div className="grid gap-5">
            {renderGroup("Subscriptions", subscriptions)}
            {renderGroup("API keys", apiKeys)}
          </div>
        )}

        {connected ? (
          <Button
            type="button"
            disabled={completeMutation.isPending}
            onClick={() => void handleFinish()}
            className="h-11 w-full rounded-[0.65rem] bg-foreground text-base font-medium text-background hover:bg-[#dadade]"
          >
            {completeMutation.isPending ? "Finishing…" : "Finish setup"}
          </Button>
        ) : (
          <button
            type="button"
            disabled={completeMutation.isPending}
            onClick={() => void handleFinish()}
            className="cursor-pointer justify-self-center text-sm text-muted-foreground transition-colors hover:text-foreground hover:underline disabled:opacity-60"
          >
            {completeMutation.isPending ? "Finishing…" : "Skip for now"}
          </button>
        )}

        <a
          href={LLM_DOCS_URL}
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
