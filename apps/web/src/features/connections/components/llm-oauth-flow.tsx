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
  /** The provider page the browser was sent to, which moves on to step two. */
  const [openedURL, setOpenedURL] = useState<string | null>(null);
  /** The blank tab that waits for the provider's page. */
  const waitingTabRef = useRef<Window | null>(null);

  const startMutation = useStartLLMAuthSessionMutation();
  const submitCodeMutation = useSubmitLLMAuthCodeMutation();
  const cancelMutation = useCancelLLMAuthSessionMutation();

  const pollQuery = useQuery(
    llmAuthSessionQueryOptions(provider.id, session?.id ?? null),
  );
  const current = pollQuery.data ?? session;
  const signInLabel = provider.sign_in_label || provider.name;
  const authorizeURL = current?.authorize_url;
  const ended =
    current?.status === "succeeded" ||
    current?.status === "failed" ||
    current?.status === "cancelled";

  function closeWaitingTab() {
    waitingTabRef.current?.close();
    waitingTabRef.current = null;
  }

  async function beginSignIn() {
    // Browsers only allow a new tab during the click, before the link is ready.
    // If this one is blocked, the next step has a button that opens the page.
    closeWaitingTab();
    const tab = window.open("", "_blank");
    if (tab) {
      tab.opener = null;
      tab.document.title = `${signInLabel} sign-in`;
      tab.document.body.textContent = `Preparing ${signInLabel} sign-in…`;
      waitingTabRef.current = tab;
    }
    setOpenedURL(null);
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
      closeWaitingTab();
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

  useEffect(() => {
    const tab = waitingTabRef.current;
    if (!tab) return;
    if (ended) {
      tab.close();
      waitingTabRef.current = null;
    } else if (authorizeURL) {
      waitingTabRef.current = null;
      if (!tab.closed) {
        tab.location.replace(authorizeURL);
        setOpenedURL(authorizeURL);
      }
    }
  }, [authorizeURL, ended]);

  useEffect(() => () => waitingTabRef.current?.close(), []);

  async function handleSubmitCode(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!current) return;
    const trimmed = code.trim();
    if (!trimmed) {
      setCodeError("Paste the sign-in code.");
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
    closeWaitingTab();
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
              `Continue with ${signInLabel}`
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

  const reopenLink = (
    <a
      href={authorizeURL}
      target="_blank"
      rel="noopener noreferrer"
      className="underline underline-offset-4 hover:text-foreground"
    >
      Open it again
    </a>
  );

  return (
    <div className="grid gap-4">
      {!authorizeURL || current.code_submitted ? (
        <div className="flex items-center gap-2 text-sm text-muted-foreground">
          <Loader2
            className="size-4 shrink-0 animate-spin text-primary"
            aria-hidden="true"
          />
          <span role="status">
            {current.code_submitted
              ? `Verifying your ${signInLabel} sign-in…`
              : `Preparing ${signInLabel} sign-in…`}
          </span>
        </div>
      ) : openedURL !== authorizeURL ? (
        <Button asChild className="w-full">
          <a
            href={authorizeURL}
            target="_blank"
            rel="noopener noreferrer"
            onClick={() => setOpenedURL(authorizeURL)}
          >
            Continue with {signInLabel}
            <ExternalLink className="size-4" aria-hidden="true" />
          </a>
        </Button>
      ) : current.wants_code ? (
        <form className="grid gap-3" onSubmit={(e) => void handleSubmitCode(e)}>
          <div className="grid gap-1.5">
            <Label htmlFor="oauth-code">Sign-in code</Label>
            <Input
              id="oauth-code"
              type="text"
              className="font-mono"
              value={code}
              onChange={(e) => setCode(e.target.value)}
              maxLength={4096}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              autoFocus
              aria-describedby="oauth-code-help"
              aria-invalid={Boolean(codeError)}
              disabled={submitCodeMutation.isPending}
            />
            {codeError ? (
              <span role="alert" className="text-xs text-destructive">
                {codeError}
              </span>
            ) : null}
          </div>
          <p className="text-sm text-muted-foreground">
            <span id="oauth-code-help">
              Sign in on the new tab, then paste the code it shows.
            </span>{" "}
            {reopenLink}
          </p>
          <Button type="submit" disabled={submitCodeMutation.isPending}>
            {submitCodeMutation.isPending ? "Verifying…" : "Verify and connect"}
          </Button>
        </form>
      ) : (
        <p className="text-sm text-muted-foreground">
          <span role="status">Finish in the new tab, then return here.</span>{" "}
          {reopenLink}
        </p>
      )}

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
