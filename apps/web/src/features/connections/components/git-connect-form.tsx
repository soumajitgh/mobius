import { useState } from "react";
import type { Provider } from "@mobius/api";
import { ExternalLink } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PasswordField } from "@/features/auth";
import { isApiError } from "@/lib/api-client";
import { useUpsertGitConnectionMutation } from "../queries";

interface GitConnectFormProps {
  provider: Provider;
  connectionId?: string;
  initialHost?: string;
  submitLabel?: string;
  onSuccess: () => void;
  onCancel?: () => void;
}

export function GitConnectForm({
  provider,
  connectionId,
  initialHost,
  submitLabel = "Verify and connect",
  onSuccess,
  onCancel,
}: GitConnectFormProps) {
  const [host, setHost] = useState(initialHost ?? "");
  const [token, setToken] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [hostError, setHostError] = useState<string | null>(null);
  const [tokenError, setTokenError] = useState<string | null>(null);

  const upsert = useUpsertGitConnectionMutation();

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError(null);
    setHostError(null);
    setTokenError(null);

    const trimmedToken = token.trim();
    if (!trimmedToken) {
      setTokenError("Enter a personal access token.");
      return;
    }

    try {
      await upsert.mutateAsync({
        provider: provider.id,
        connectionId,
        body: {
          token: trimmedToken,
          ...(!connectionId && provider.capabilities.custom_host && host.trim()
            ? { host: host.trim() }
            : {}),
        },
      });
      onSuccess();
    } catch (err) {
      if (isApiError(err)) {
        if (err.fields?.host) {
          setHostError(`Invalid host (${err.fields.host}).`);
        }
        if (err.fields?.token) {
          setTokenError(`Invalid token (${err.fields.token}).`);
        }
        setError(err.title || err.message);
        return;
      }
      setError(
        "Could not verify this token. Check your connection and try again.",
      );
    }
  }

  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => void handleSubmit(e)}
      noValidate
    >
      {error ? (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      ) : null}

      {!connectionId && provider.capabilities.custom_host ? (
        <div className="grid gap-2">
          <Label htmlFor="git-host">Host (optional)</Label>
          <Input
            id="git-host"
            type="text"
            value={host}
            onChange={(e) => setHost(e.target.value)}
            placeholder={
              provider.host_placeholder || provider.default_host || ""
            }
            autoComplete="off"
            spellCheck={false}
            aria-invalid={Boolean(hostError)}
            disabled={upsert.isPending}
          />
          {hostError ? (
            <span role="alert" className="text-xs text-destructive">
              {hostError}
            </span>
          ) : null}
        </div>
      ) : null}

      <div className="grid gap-2">
        <div className="flex items-center justify-between gap-2">
          <Label htmlFor="git-token">
            {provider.token_label || "Access token"}
          </Label>
          {provider.token_url ? (
            <a
              href={provider.token_url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground hover:underline"
            >
              Create token
              <ExternalLink className="size-3" aria-hidden="true" />
            </a>
          ) : null}
        </div>
        <PasswordField
          id="git-token"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          placeholder={provider.token_placeholder || "Access token"}
          autoComplete="off"
          spellCheck={false}
          aria-invalid={Boolean(tokenError)}
          disabled={upsert.isPending}
        />
        {tokenError ? (
          <span role="alert" className="text-xs text-destructive">
            {tokenError}
          </span>
        ) : null}
      </div>

      <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
        {onCancel ? (
          <Button
            type="button"
            variant="ghost"
            disabled={upsert.isPending}
            onClick={onCancel}
          >
            Cancel
          </Button>
        ) : null}
        <Button
          type="submit"
          disabled={upsert.isPending}
          className={onCancel ? "" : "w-full"}
        >
          {upsert.isPending ? "Verifying…" : submitLabel}
        </Button>
      </div>
    </form>
  );
}
