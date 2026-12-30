import { useState } from "react";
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

const MAX_TITLE_LENGTH = 80;

export interface RenameSessionTarget {
  id: string;
  title: string;
}

interface RenameSessionDialogProps {
  target: RenameSessionTarget | null;
  pending?: boolean;
  onOpenChange: (open: boolean) => void;
  onSubmit: (sessionId: string, title: string) => Promise<void> | void;
}

function RenameSessionForm({
  target,
  pending,
  onCancel,
  onSubmit,
}: {
  target: RenameSessionTarget;
  pending: boolean;
  onCancel: () => void;
  onSubmit: (sessionId: string, title: string) => Promise<void> | void;
}) {
  const [title, setTitle] = useState(target.title);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();

    const trimmed = title.trim();
    if (!trimmed) {
      setError("Enter a session name.");
      return;
    }
    if (Array.from(trimmed).length > MAX_TITLE_LENGTH) {
      setError(`Name must be ${MAX_TITLE_LENGTH} characters or fewer.`);
      return;
    }

    setError(null);
    try {
      await onSubmit(target.id, trimmed);
      onCancel();
    } catch {
      // Mutation handles toast error; keep dialog open so user can retry.
    }
  }

  return (
    <form className="grid gap-5" onSubmit={(e) => void handleSubmit(e)}>
      <div className="grid gap-2">
        <Label htmlFor="rename-session-input">Name</Label>
        <Input
          id="rename-session-input"
          type="text"
          value={title}
          autoFocus
          onFocus={(event) => event.currentTarget.select()}
          onChange={(event) => setTitle(event.target.value)}
          maxLength={MAX_TITLE_LENGTH}
          autoComplete="off"
          spellCheck={false}
          aria-invalid={Boolean(error)}
          disabled={pending}
        />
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
          Cancel
        </Button>
        <Button type="submit" disabled={pending}>
          {pending ? "Saving…" : "Save"}
        </Button>
      </DialogFooter>
    </form>
  );
}

export function RenameSessionDialog({
  target,
  pending = false,
  onOpenChange,
  onSubmit,
}: RenameSessionDialogProps) {
  return (
    <Dialog open={Boolean(target)} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Rename session</DialogTitle>
        </DialogHeader>
        {target ? (
          <RenameSessionForm
            key={target.id}
            target={target}
            pending={pending}
            onCancel={() => onOpenChange(false)}
            onSubmit={onSubmit}
          />
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
