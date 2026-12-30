import { useState } from "react";
import type { SessionPRDraft } from "@mobius/api";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  ArrowUp,
  ExternalLink,
  GitBranch,
  GitPullRequest,
  Loader2,
  RefreshCw,
  Sparkles,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { prStateLabel } from "@/lib/format";
import {
  sessionPRQueryOptions,
  useDraftPRMutation,
  usePushBranchMutation,
  useSubmitPRMutation,
  useSyncPRMutation,
} from "../queries";

interface SessionPRDialogProps {
  sessionId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

export function SessionPRDialog({
  sessionId,
  open,
  onOpenChange,
}: SessionPRDialogProps) {
  const prQuery = useQuery(sessionPRQueryOptions(sessionId, open));
  const draftMutation = useDraftPRMutation(sessionId);
  const submitMutation = useSubmitPRMutation(sessionId);
  const syncMutation = useSyncPRMutation(sessionId);
  const pushMutation = usePushBranchMutation(sessionId);

  const [draftData, setDraftData] = useState<SessionPRDraft | null>(null);
  const [titleInput, setTitleInput] = useState<string | null>(null);
  const [body, setBody] = useState("");
  const [baseInput, setBaseInput] = useState<string | null>(null);
  const [commitMessage, setCommitMessage] = useState("");
  const [isDraftPR, setIsDraftPR] = useState(false);

  const view = prQuery.data;
  const title = titleInput ?? view?.pull_request?.title ?? "";
  const base = baseInput ?? view?.base ?? "";

  async function handleGenerateDraft() {
    try {
      const next = await draftMutation.mutateAsync();
      setDraftData(next);
      setTitleInput(next.title);
      setBody(next.body);
      setBaseInput(next.base);
      setCommitMessage(next.commit_message);
    } catch {
      // Mutation toast shows error.
    }
  }

  async function handleSubmitPR(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!title.trim()) return;
    try {
      await submitMutation.mutateAsync({
        title: title.trim(),
        body: body.trim(),
        base: base.trim() || undefined,
        commit_message: commitMessage.trim() || undefined,
        draft: isDraftPR,
      });
      onOpenChange(false);
    } catch {
      // Mutation toast shows error.
    }
  }

  async function handlePush() {
    try {
      await pushMutation.mutateAsync(commitMessage.trim() || undefined);
    } catch {
      // Mutation toast shows error.
    }
  }

  const commits = draftData?.commits ?? view?.commits ?? [];
  const hasUncommitted =
    draftData?.has_uncommitted ?? view?.has_uncommitted ?? false;
  const existingPR = view?.pull_request;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <GitPullRequest
              className="size-4 text-primary"
              aria-hidden="true"
            />
            {existingPR ? `Pull Request #${existingPR.number}` : "Pull request"}
          </DialogTitle>
        </DialogHeader>

        {prQuery.isPending ? (
          <div className="flex items-center gap-2.5 py-6 text-sm text-muted-foreground">
            <Loader2 className="size-4 animate-spin" aria-hidden="true" />
            Loading branch and pull request status…
          </div>
        ) : prQuery.isError || !view ? (
          <p className="py-4 text-sm text-destructive">
            Could not load pull request details for this session.
          </p>
        ) : (
          <div className="grid gap-4">
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-background px-3 py-2 text-xs">
              <span className="flex items-center gap-1.5 font-mono text-muted-foreground">
                <GitBranch className="size-3.5" aria-hidden="true" />
                <span className="text-foreground">
                  {view.branch.replace(/^mobius\/session\//, "")}
                </span>
                <span>→</span>
                <span>{view.base}</span>
              </span>
              {draftData ? (
                <span className="font-mono tabular-nums">
                  {draftData.files} files ·{" "}
                  <span className="text-status-ready">
                    +{draftData.additions}
                  </span>{" "}
                  <span className="text-destructive">
                    −{draftData.deletions}
                  </span>
                </span>
              ) : null}
            </div>

            {existingPR ? (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-3.5 py-2.5">
                <div className="flex items-center gap-2">
                  <Badge variant="secondary">
                    {prStateLabel(existingPR.state)}
                  </Badge>
                  <span className="text-sm font-medium text-foreground">
                    #{existingPR.number}
                  </span>
                </div>
                <div className="flex items-center gap-2">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={syncMutation.isPending}
                    onClick={() => syncMutation.mutate()}
                  >
                    <RefreshCw
                      className={
                        syncMutation.isPending
                          ? "size-3 animate-spin"
                          : "size-3"
                      }
                      aria-hidden="true"
                    />
                    Refresh
                  </Button>
                  {existingPR.url ? (
                    <Button asChild size="xs" variant="secondary">
                      <a
                        href={existingPR.url}
                        target="_blank"
                        rel="noopener noreferrer"
                      >
                        Open PR
                        <ExternalLink className="size-3" aria-hidden="true" />
                      </a>
                    </Button>
                  ) : null}
                </div>
              </div>
            ) : null}

            {!view.git_connected ? (
              <p className="rounded-lg border border-border bg-background px-3.5 py-2.5 text-xs text-muted-foreground">
                Connect a Git provider token in{" "}
                <Link
                  to="/settings/git"
                  className="text-primary underline underline-offset-4"
                >
                  Git providers
                </Link>{" "}
                to push branches and open pull requests.
              </p>
            ) : null}

            {commits.length > 0 ? (
              <div className="grid gap-1.5">
                <span className="text-xs font-medium text-muted-foreground">
                  Commits ({commits.length})
                </span>
                <ul className="max-h-32 divide-y divide-border/60 overflow-y-auto rounded-lg border border-border bg-background text-xs">
                  {commits.map((c) => (
                    <li
                      key={c.hash}
                      className="flex items-center gap-2 px-3 py-1.5"
                    >
                      <code className="shrink-0 font-mono text-[0.7rem] text-primary">
                        {c.hash.slice(0, 7)}
                      </code>
                      <span className="min-w-0 flex-1 truncate text-foreground">
                        {c.subject}
                      </span>
                      <span className="shrink-0 text-muted-foreground">
                        {c.relative_time}
                      </span>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}

            <div className="flex items-center justify-between gap-2">
              <span className="text-xs text-muted-foreground">
                {draftData?.generated
                  ? "Draft generated from branch diff."
                  : "Generate a title, summary, and commit message from changes."}
              </span>
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={draftMutation.isPending || view.busy}
                onClick={() => void handleGenerateDraft()}
              >
                {draftMutation.isPending ? (
                  <Loader2 className="size-3 animate-spin" aria-hidden="true" />
                ) : (
                  <Sparkles className="size-3" aria-hidden="true" />
                )}
                {draftData ? "Regenerate draft" : "Generate draft"}
              </Button>
            </div>

            <form
              className="grid gap-3.5"
              onSubmit={(e) => void handleSubmitPR(e)}
            >
              {hasUncommitted ? (
                <div className="grid gap-1.5">
                  <Label htmlFor="pr-commit-msg">Commit message</Label>
                  <Input
                    id="pr-commit-msg"
                    value={commitMessage}
                    onChange={(e) => setCommitMessage(e.target.value)}
                    placeholder="Commit uncommitted workspace changes before pushing"
                    maxLength={500}
                  />
                </div>
              ) : null}

              <div className="grid gap-1.5">
                <Label htmlFor="pr-title">Title</Label>
                <Input
                  id="pr-title"
                  value={title}
                  onChange={(e) => setTitleInput(e.target.value)}
                  placeholder="Pull request title"
                  maxLength={200}
                  required
                />
              </div>

              <div className="grid gap-1.5">
                <Label htmlFor="pr-body">Description</Label>
                <Textarea
                  id="pr-body"
                  value={body}
                  onChange={(e) => setBody(e.target.value)}
                  placeholder="Summarize the changes in this session…"
                  rows={5}
                  maxLength={16384}
                />
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="grid gap-1.5">
                  <Label htmlFor="pr-base">Base branch</Label>
                  <Input
                    id="pr-base"
                    value={base}
                    onChange={(e) => setBaseInput(e.target.value)}
                    maxLength={255}
                    className="font-mono text-xs"
                  />
                </div>
                {!existingPR ? (
                  <label className="flex items-center gap-2 self-end pb-2 text-sm text-foreground">
                    <Checkbox
                      checked={isDraftPR}
                      onCheckedChange={(v) => setIsDraftPR(Boolean(v))}
                    />
                    Create as draft PR
                  </label>
                ) : null}
              </div>

              <div className="flex flex-wrap items-center justify-end gap-2 pt-2">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={
                    !view.git_connected || view.busy || pushMutation.isPending
                  }
                  onClick={() => void handlePush()}
                >
                  <ArrowUp className="size-3.5" aria-hidden="true" />
                  {pushMutation.isPending ? "Pushing…" : "Push branch"}
                </Button>
                <Button
                  type="submit"
                  size="sm"
                  disabled={
                    !view.git_connected ||
                    view.busy ||
                    !title.trim() ||
                    submitMutation.isPending
                  }
                >
                  {submitMutation.isPending
                    ? "Submitting…"
                    : existingPR
                      ? "Update pull request"
                      : "Create pull request"}
                </Button>
              </div>
            </form>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
