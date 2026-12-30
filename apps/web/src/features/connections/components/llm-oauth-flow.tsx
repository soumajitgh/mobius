import { useEffect, useRef, useState } from "react";
import type { LLMAuthSession, LLMProviderCatalogItem } from "@mobius/api";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLink, Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { isApiError } from "@/lib/api-client";
import {
  connectionsKeys,
  llmAuthSessionQueryOptions,
  useCancelLLMAuthSessionMutation,
  useStartLLMAuthSessionMutation,
  useSubmitLLMAuthCodeMutation,
} from "../queries";

interface LLMOAuthFlowProps {
  provider: LLMProviderCatalogItem;
  connectionId?: string;
  name?: string;
  onSuccess: () => void;
  onCancel?: () => void;
}

export function LLMOAuthFlow({
  provider,
  connectionId,
  name,
  onSuccess,
  onCancel,
}: LLMOAuthFlowProps) {
  const qc = useQueryClient();
  const [session, setSession] = useState<LLMAuthSession | null>(null);
  const [startError, setStartError] = useState<string | null>(null);
  const [code, setCode] = useState("");
  const [codeError, setCodeError] = useState<string | null>(null);
  const completedRef = useRef(false);

  const startMutation = useStartLLMAuthSessionMutation();
  const submitCodeMutation = useSubmitLLMAuthCodeMutation();
  const cancelMutation = useCancelLLMAuthSessionMutation();

  const pollQuery = useQuery(
    llmAuthSessionQueryOptions(provider.id, session?.id ?? null),
  );
  const current = pollQuery.data ?? session;

  async function beginSignIn() {
    setStartError(null);
    setCode("");
    setCodeError(null);
    completedRef.current = false;
    try {
      const started = await startMutation.mutateAsync({
        provider: provider.id,
        body: {
          ...(connectionId ? { connection_id: connectionId } : {}),
          ...(name ? { name } : {}),
        },
      });
      setSession(started);
    } catch (err) {
      if (isApiError(err)) {
        setStartError(err.title || err.message);
      } else {
        setStartError("Could not start sign-in. Try again.");
      }
    }
  }

  useEffect(() => {
    if (current?.status === "succeeded" && !completedRef.current) {
      completedRef.current = true;
      void qc.invalidateQueries({ queryKey: connectionsKeys.llm() });
      void qc.invalidateQueries({ queryKey: ["onboarding"] });
      onSuccess();
    }
  }, [current?.status, onSuccess, qc]);

  async function handleSubmitCode(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!current) return;
    const trimmed = code.trim();
    if (!trimmed) {
      setCodeError("Paste the authorization code or callback URL.");
      return;
    }
    setCodeError(null);
    try {
      const updated = await submitCodeMutation.mutateAsync({
        provider: provider.id,
        sessionId: current.id,
        code: trimmed,
      });
      setSession(updated);
      setCode("");
    } catch (err) {
      setCodeError(
        isApiError(err)
          ? err.title || err.message
          : "Could not submit the sign-in code.",
      );
    }
  }

  async function handleCancel() {
    if (
      current &&
      (current.status === "pending" ||
        current.status === "awaiting_code" ||
        current.status === "completing")
    ) {
      try {
        await cancelMutation.mutateAsync({
          provider: provider.id,
          sessionId: current.id,
        });
      } catch {
        // Ignore cancellation errors on already-finished attempts.
      }
    }
    setSession(null);
    onCancel?.();
  }

  const signInLabel = provider.sign_in_label || provider.name;

  if (!current) {
    return (
      <div className="grid gap-4">
        {startError ? (
          <p role="alert" className="text-sm text-destructive">
            {startError}
          </p>
        ) : null}
        <p className="text-sm text-muted-foreground">
          Sign in with your {signInLabel} account to run sessions on your
          subscription without managing an API key.
        </p>
        <div className="flex flex-wrap items-center justify-end gap-2">
          {onCancel ? (
            <Button
              type="button"
              variant="ghost"
              disabled={startMutation.isPending}
              onClick={() => void handleCancel()}
            >
              Cancel
            </Button>
          ) : null}
          <Button
            type="button"
            disabled={startMutation.isPending}
            onClick={() => void beginSignIn()}
            className={onCancel ? "" : "w-full"}
          >
            {startMutation.isPending ? (
              <>
                <Loader2 className="size-4 animate-spin" aria-hidden="true" />
                Starting sign-in…
              </>
            ) : (
              `Sign in with ${signInLabel}`
            )}
          </Button>
        </div>
      </div>
    );
  }

  if (current.status === "failed" || current.status === "cancelled") {
    return (
      <div className="grid gap-4">
        <p role="alert" className="text-sm text-destructive">
          {current.error_message ||
            (current.status === "cancelled"
              ? "Sign-in was cancelled."
              : "Sign-in did not complete.")}
        </p>
        <div className="flex flex-wrap items-center justify-end gap-2">
          {onCancel ? (
            <Button type="button" variant="ghost" onClick={onCancel}>
              Close
            </Button>
          ) : null}
          <Button type="button" onClick={() => void beginSignIn()}>
            Try again
          </Button>
        </div>
      </div>
    );
  }

  return (
    <div className="grid gap-4">
      <div className="flex items-center gap-2 text-sm text-muted-foreground">
        <Loader2
          className="size-4 shrink-0 animate-spin text-primary"
          aria-hidden="true"
        />
        <span>
          {current.code_submitted
            ? `Finishing ${signInLabel} sign-in…`
            : current.authorize_url
              ? `Waiting for ${signInLabel} sign-in…`
              : `Preparing ${signInLabel} sign-in…`}
        </span>
      </div>

      {current.authorize_url ? (
        <Button asChild className="w-full">
          <a
            href={current.authorize_url}
            target="_blank"
            rel="noopener noreferrer"
          >
            Continue to {signInLabel}
            <ExternalLink className="size-4" aria-hidden="true" />
          </a>
        </Button>
      ) : null}

      {current.wants_code && !current.code_submitted ? (
        <form
          className="grid gap-3 rounded-xl border border-border bg-background p-4"
          onSubmit={(e) => void handleSubmitCode(e)}
        >
          <div className="grid gap-1.5">
            <Label htmlFor="oauth-code">Authorization code</Label>
            <Input
              id="oauth-code"
              type="text"
              value={code}
              onChange={(e) => setCode(e.target.value)}
              placeholder="Paste the code or callback URL"
              autoComplete="off"
              spellCheck={false}
              aria-invalid={Boolean(codeError)}
              disabled={submitCodeMutation.isPending}
            />
            {codeError ? (
              <span role="alert" className="text-xs text-destructive">
                {codeError}
              </span>
            ) : null}
          </div>
          <Button
            type="submit"
            size="sm"
            variant="secondary"
            disabled={submitCodeMutation.isPending}
          >
            {submitCodeMutation.isPending ? "Submitting…" : "Submit code"}
          </Button>
        </form>
      ) : null}

      <div className="flex justify-end">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={cancelMutation.isPending}
          onClick={() => void handleCancel()}
        >
          Cancel sign-in
        </Button>
      </div>
    </div>
  );
}
