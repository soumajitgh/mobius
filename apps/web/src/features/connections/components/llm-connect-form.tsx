import { useState } from "react";
import type { LLMProviderCatalogItem } from "@mobius/api";
import { ExternalLink } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PasswordField } from "@/features/auth";
import { isApiError } from "@/lib/api-client";
import {
  useCreateLLMConnectionMutation,
  useUpdateLLMConnectionMutation,
} from "../queries";

interface LLMApiKeyFormProps {
  provider: LLMProviderCatalogItem;
  /** When set, replaces the API key of an existing connection instead of creating one. */
  connectionId?: string;
  initialName?: string;
  showNameField?: boolean;
  submitLabel?: string;
  onSuccess: () => void;
  onCancel?: () => void;
}

export function LLMApiKeyForm({
  provider,
  connectionId,
  initialName = "",
  showNameField = false,
  submitLabel,
  onSuccess,
  onCancel,
}: LLMApiKeyFormProps) {
  const [name, setName] = useState(initialName || provider.name);
  const [apiKey, setApiKey] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [keyError, setKeyError] = useState<string | null>(null);

  const createMutation = useCreateLLMConnectionMutation();
  const updateMutation = useUpdateLLMConnectionMutation();
  const pending = createMutation.isPending || updateMutation.isPending;

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError(null);
    setKeyError(null);

    const trimmedKey = apiKey.trim();
    if (!trimmedKey) {
      setKeyError("Enter an API key.");
      return;
    }

    try {
      if (connectionId) {
        await updateMutation.mutateAsync({
          provider: provider.id,
          connectionId,
          body: {
            api_key: trimmedKey,
            ...(showNameField && name.trim() ? { name: name.trim() } : {}),
          },
        });
      } else {
        await createMutation.mutateAsync({
          provider: provider.id,
          body: {
            api_key: trimmedKey,
            name: (showNameField ? name.trim() : "") || provider.name,
          },
        });
      }
      onSuccess();
    } catch (err) {
      if (isApiError(err)) {
        if (err.fields?.api_key) {
          setKeyError(`Invalid API key (${err.fields.api_key}).`);
        }
        setError(err.title || err.message);
        return;
      }
      setError(
        "Could not verify this API key. Check your connection and try again.",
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

      {showNameField ? (
        <div className="grid gap-2">
          <Label htmlFor="llm-connection-name">Label</Label>
          <Input
            id="llm-connection-name"
            type="text"
            value={name}
            onChange={(e) => setName(e.target.value)}
            maxLength={80}
            autoComplete="off"
            disabled={pending}
          />
        </div>
      ) : null}

      <div className="grid gap-2">
        <div className="flex items-center justify-between gap-2">
          <Label htmlFor="llm-api-key">API key</Label>
          {provider.key_url ? (
            <a
              href={provider.key_url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground hover:underline"
            >
              Get API key
              <ExternalLink className="size-3" aria-hidden="true" />
            </a>
          ) : null}
        </div>
        <PasswordField
          id="llm-api-key"
          value={apiKey}
          onChange={(e) => setApiKey(e.target.value)}
          placeholder="sk-…"
          autoComplete="off"
          spellCheck={false}
          aria-invalid={Boolean(keyError)}
          disabled={pending}
        />
        {keyError ? (
          <span role="alert" className="text-xs text-destructive">
            {keyError}
          </span>
        ) : null}
      </div>

      <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
        {onCancel ? (
          <Button
            type="button"
            variant="ghost"
            disabled={pending}
            onClick={onCancel}
          >
            Cancel
          </Button>
        ) : null}
        <Button
          type="submit"
          disabled={pending}
          className={onCancel ? "" : "w-full"}
        >
          {pending
            ? "Verifying…"
            : (submitLabel ??
              (connectionId ? "Replace key" : "Verify and connect"))}
        </Button>
      </div>
    </form>
  );
}
