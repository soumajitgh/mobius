import { useState } from "react";
import type { Account } from "@mobius/api";
import { toast } from "sonner";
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
import { isApiError } from "@/lib/api-client";
import { useUpdateAccountMutation } from "../queries";

function EditAccountForm({
  account,
  onCancel,
  onSaved,
}: {
  account: Account;
  onCancel: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(account.name);
  const [gitAuthorName, setGitAuthorName] = useState(
    account.git_author_name ?? "",
  );
  const [gitAuthorEmail, setGitAuthorEmail] = useState(
    account.git_author_email ?? "",
  );
  const [formError, setFormError] = useState<string | null>(null);
  const [nameError, setNameError] = useState<string | null>(null);
  const [gitNameError, setGitNameError] = useState<string | null>(null);
  const [gitEmailError, setGitEmailError] = useState<string | null>(null);

  const updateMutation = useUpdateAccountMutation();

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setFormError(null);
    setNameError(null);
    setGitNameError(null);
    setGitEmailError(null);

    const trimmedName = name.trim();
    if (trimmedName.length < 2 || trimmedName.length > 100) {
      setNameError("Enter a name between 2 and 100 characters.");
      return;
    }

    try {
      await updateMutation.mutateAsync({
        name: trimmedName,
        git_author_name: gitAuthorName.trim(),
        git_author_email: gitAuthorEmail.trim(),
      });
      toast.success("Account and Git author settings saved.");
      onSaved();
    } catch (error) {
      if (isApiError(error) && error.fields) {
        if (error.fields.name) {
          setNameError("Enter a name between 2 and 100 characters.");
        }
        if (error.fields.git_author_name) {
          setGitNameError("Enter up to 100 valid characters.");
        }
        if (error.fields.git_author_email) {
          setGitEmailError("Enter a valid email address or leave blank.");
        }
        if (
          !error.fields.name &&
          !error.fields.git_author_name &&
          !error.fields.git_author_email
        ) {
          setFormError("Check the highlighted fields.");
        }
        return;
      }
      setFormError("Could not save account settings. Try again.");
    }
  }

  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => void handleSubmit(e)}
      noValidate
    >
      {formError ? (
        <p role="alert" className="text-sm text-destructive">
          {formError}
        </p>
      ) : null}

      <div className="grid gap-1.5">
        <Label htmlFor="account-name">Name</Label>
        <Input
          id="account-name"
          type="text"
          value={name}
          onChange={(e) => setName(e.target.value)}
          required
          minLength={2}
          maxLength={100}
          autoComplete="name"
          aria-invalid={Boolean(nameError)}
          disabled={updateMutation.isPending}
        />
        {nameError ? (
          <span role="alert" className="text-xs text-destructive">
            {nameError}
          </span>
        ) : null}
        <p className="text-xs text-muted-foreground">
          Your display name in Mobius.
        </p>
      </div>

      <div className="grid gap-1.5">
        <Label htmlFor="account-email">Email</Label>
        <Input
          id="account-email"
          type="email"
          value={account.email}
          readOnly
          disabled
          className="opacity-75"
        />
        <p className="text-xs text-muted-foreground">
          Your sign-in email is read-only.
        </p>
      </div>

      <div className="grid gap-1.5">
        <Label htmlFor="git-author-name">Git author name</Label>
        <Input
          id="git-author-name"
          type="text"
          value={gitAuthorName}
          onChange={(e) => setGitAuthorName(e.target.value)}
          maxLength={100}
          autoComplete="off"
          placeholder={name || account.name}
          aria-invalid={Boolean(gitNameError)}
          disabled={updateMutation.isPending}
        />
        {gitNameError ? (
          <span role="alert" className="text-xs text-destructive">
            {gitNameError}
          </span>
        ) : null}
        <p className="text-xs text-muted-foreground">
          Leave blank to use your display name.
        </p>
      </div>

      <div className="grid gap-1.5">
        <Label htmlFor="git-author-email">Git author email</Label>
        <Input
          id="git-author-email"
          type="email"
          value={gitAuthorEmail}
          onChange={(e) => setGitAuthorEmail(e.target.value)}
          maxLength={254}
          autoComplete="off"
          spellCheck={false}
          placeholder={account.email}
          className="font-mono"
          aria-invalid={Boolean(gitEmailError)}
          disabled={updateMutation.isPending}
        />
        {gitEmailError ? (
          <span role="alert" className="text-xs text-destructive">
            {gitEmailError}
          </span>
        ) : null}
        <p className="text-xs text-muted-foreground">
          Leave blank to use your sign-in email.
        </p>
      </div>

      <DialogFooter>
        <Button
          type="button"
          variant="outline"
          disabled={updateMutation.isPending}
          onClick={onCancel}
        >
          Cancel
        </Button>
        <Button type="submit" disabled={updateMutation.isPending}>
          {updateMutation.isPending ? "Saving…" : "Save changes"}
        </Button>
      </DialogFooter>
    </form>
  );
}

interface EditAccountDialogProps {
  open: boolean;
  account: Account | null;
  onOpenChange: (open: boolean) => void;
}

export function EditAccountDialog({
  open,
  account,
  onOpenChange,
}: EditAccountDialogProps) {
  return (
    <Dialog open={open && Boolean(account)} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Edit account</DialogTitle>
        </DialogHeader>
        {open && account ? (
          <EditAccountForm
            key={`${account.id}-${account.name}-${account.git_author_name ?? ""}-${account.git_author_email ?? ""}`}
            account={account}
            onCancel={() => onOpenChange(false)}
            onSaved={() => onOpenChange(false)}
          />
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
