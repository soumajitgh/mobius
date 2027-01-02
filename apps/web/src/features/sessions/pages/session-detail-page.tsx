import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import {
  AlertCircle,
  Code2,
  ExternalLink,
  GitPullRequest,
  MoreVertical,
  Pencil,
  RotateCw,
  Star,
  Trash2,
} from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  AdminPage,
  useAdminShell,
  useDeleteSessionMutation,
  useToggleSessionStarMutation,
} from "@/features/navigation";
import { prStateLabel } from "@/lib/format";
import { SessionMetricsSparklines } from "../components/session-metrics-sparklines";
import { SessionPRDialog } from "../components/session-pr-dialog";
import { TranscriptView } from "../components/transcript-view";
import { useSessionTranscript } from "../hooks/use-session-transcript";
import {
  llmProfilesQueryOptions,
  sessionDetailQueryOptions,
  useOpenEditorMutation,
  useReplyPermissionMutation,
  useStartSessionMutation,
  useSwitchSessionProfileMutation,
} from "../queries";

const SUBSCRIPTION_PROVIDERS = new Set([
  "chatgpt",
  "claude",
  "claude-subscription",
  "antigravity",
  "antigravity-subscription",
]);

interface SessionDetailPageProps {
  projectId: string;
  sessionId: string;
}

export function SessionDetailPage({ sessionId }: SessionDetailPageProps) {
  const navigate = useNavigate();
  const { openRenameSession, openConfirm } = useAdminShell();

  const [prDialogOpen, setPrDialogOpen] = useState(false);
  const [selectedProfile, setSelectedProfile] = useState<string>("");

  const sessionQuery = useQuery(sessionDetailQueryOptions(sessionId));
  const session = sessionQuery.data;

  const isFailed = session?.lifecycle === "failed";
  const isReadyOrStarting = Boolean(session) && session?.lifecycle !== "failed";
  const isReady =
    Boolean(session) &&
    session?.lifecycle !== "starting" &&
    session?.lifecycle !== "failed";

  const transcript = useSessionTranscript(sessionId, isReadyOrStarting);
  const profilesQuery = useQuery(llmProfilesQueryOptions(isFailed));

  const startMutation = useStartSessionMutation(sessionId);
  const switchProfile = useSwitchSessionProfileMutation(sessionId);
  const replyPermission = useReplyPermissionMutation(sessionId);
  const openEditor = useOpenEditorMutation(sessionId);
  const toggleStar = useToggleSessionStarMutation();
  const deleteSession = useDeleteSessionMutation();

  const compatibleProfiles = useMemo(() => {
    const all = profilesQuery.data?.items ?? [];
    if (!session) return { subscriptions: [], apiKeys: [] };
    const usable = all.filter((p) => p.harnesses.includes(session.harness));
    return {
      subscriptions: usable.filter((p) =>
        SUBSCRIPTION_PROVIDERS.has(p.provider_id),
      ),
      apiKeys: usable.filter((p) => !SUBSCRIPTION_PROVIDERS.has(p.provider_id)),
    };
  }, [profilesQuery.data, session]);

  async function handleOpenEditor() {
    try {
      const res = await openEditor.mutateAsync();
      window.open(res.url, "_blank", "noopener,noreferrer");
    } catch {
      // Mutation toast shows error.
    }
  }

  function handleDelete() {
    if (!session) return;
    openConfirm({
      title: "Delete session",
      description: `Delete “${session.title}”? Its sandbox and workspace are removed.`,
      confirmLabel: "Delete session",
      variant: "destructive",
      onConfirm: async () => {
        await deleteSession.mutateAsync(session.id);
        await navigate({ to: "/", replace: true });
      },
    });
  }

  if (sessionQuery.isPending) {
    return (
      <AdminPage title="Session" width="narrow">
        <div className="grid gap-3">
          <div className="h-20 animate-pulse rounded-xl bg-card" />
          <div className="h-40 animate-pulse rounded-xl bg-card" />
        </div>
      </AdminPage>
    );
  }

  if (sessionQuery.isError || !session) {
    return (
      <AdminPage title="Session not found" width="narrow">
        <Alert variant="destructive">
          <AlertCircle className="size-4" />
          <AlertTitle>Session unavailable</AlertTitle>
          <AlertDescription>
            This session could not be loaded or no longer exists.
          </AlertDescription>
        </Alert>
      </AdminPage>
    );
  }

  const pr = session.pull_request;
  const activeProfileId = selectedProfile || session.profile_id || "";

  const titleMeta = (
    <div className="flex items-center gap-2">
      <button
        type="button"
        onClick={() =>
          openRenameSession({ id: session.id, title: session.title })
        }
        aria-label={`Rename ${session.title}`}
        title="Rename session"
        className="grid size-7 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
      >
        <Pencil className="size-3.5" aria-hidden="true" />
      </button>
      {pr && pr.number > 0 && pr.url ? (
        <a
          href={pr.url}
          target="_blank"
          rel="noopener noreferrer"
          title={`Pull Request #${pr.number} (${prStateLabel(pr.state)}) — Open on Git provider`}
          className="inline-flex items-center gap-1 rounded-full border border-border bg-card px-2 py-0.5 font-mono text-xs text-muted-foreground transition-colors hover:border-primary/50 hover:text-foreground"
        >
          <GitPullRequest className="size-3" aria-hidden="true" />#{pr.number}
        </a>
      ) : null}
    </div>
  );

  const headerActions = (
    <div className="flex items-center gap-1.5">
      {isReady ? (
        <>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={openEditor.isPending}
            onClick={() => void handleOpenEditor()}
            title="Open this session's workspace in the web editor"
          >
            <Code2 className="size-3.5" aria-hidden="true" />
            <span className="hidden sm:inline">Open Editor</span>
            <ExternalLink className="size-3 opacity-70" aria-hidden="true" />
          </Button>

          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setPrDialogOpen(true)}
            title={
              pr && pr.number > 0
                ? `Pull Request #${pr.number} (${prStateLabel(pr.state)})`
                : "Push branch or create a pull request"
            }
          >
            <GitPullRequest className="size-3.5" aria-hidden="true" />
            <span>
              {pr && pr.number > 0 ? `PR #${pr.number}` : "Create PR"}
            </span>
          </Button>

          <SessionMetricsSparklines sessionId={session.id} enabled={isReady} />
        </>
      ) : null}

      <button
        type="button"
        onClick={() =>
          toggleStar.mutate({
            sessionId: session.id,
            starred: !session.starred,
          })
        }
        aria-pressed={session.starred}
        aria-label={session.starred ? "Unstar session" : "Star session"}
        title={
          session.starred
            ? "Unpin from the sidebar"
            : "Pin to the top of the sidebar"
        }
        className="grid size-8 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
      >
        <Star
          className={cn("size-4", session.starred && "fill-star text-star")}
          aria-hidden="true"
        />
      </button>

      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button
            type="button"
            aria-label="Session actions"
            title="More actions"
            className="grid size-8 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
          >
            <MoreVertical className="size-4" aria-hidden="true" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-48">
          {isReady ? (
            <DropdownMenuItem
              disabled={startMutation.isPending}
              onSelect={() => startMutation.mutate()}
            >
              <RotateCw className="size-4" aria-hidden="true" />
              Restart harness
            </DropdownMenuItem>
          ) : null}
          <DropdownMenuItem variant="destructive" onSelect={handleDelete}>
            <Trash2 className="size-4" aria-hidden="true" />
            Delete session
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );

  return (
    <AdminPage
      title={session.title}
      width="narrow"
      tabs={titleMeta}
      actions={headerActions}
    >
      {isFailed ? (
        <section
          aria-labelledby="session-failed-title"
          className="grid gap-4 rounded-2xl border border-border bg-card p-6"
        >
          <header className="grid gap-1">
            <h2
              id="session-failed-title"
              className="text-lg font-semibold tracking-tight"
            >
              The session could not start
            </h2>
            <p className="text-sm text-muted-foreground">
              Fix the problem below, then start the session again.
            </p>
          </header>

          {session.last_error ? (
            <Alert variant="destructive">
              <AlertCircle className="size-4" />
              <AlertTitle>Start failed</AlertTitle>
              <AlertDescription>{session.last_error}</AlertDescription>
            </Alert>
          ) : null}

          {session.harness_version || session.harness ? (
            <p className="text-sm text-muted-foreground">
              Harness: {session.harness_version || session.harness}
            </p>
          ) : null}

          {compatibleProfiles.subscriptions.length +
            compatibleProfiles.apiKeys.length >
          0 ? (
            <div className="grid gap-2">
              <span className="text-sm font-medium">Model</span>
              <div className="flex flex-wrap items-center gap-2">
                <Select
                  value={activeProfileId}
                  onValueChange={setSelectedProfile}
                >
                  <SelectTrigger className="w-72" aria-label="Model">
                    <SelectValue placeholder="Choose a model" />
                  </SelectTrigger>
                  <SelectContent>
                    {compatibleProfiles.subscriptions.length > 0 ? (
                      <SelectGroup>
                        <SelectLabel>Subscriptions</SelectLabel>
                        {compatibleProfiles.subscriptions.map((p) => (
                          <SelectItem key={p.id} value={p.id}>
                            {p.connection_name || p.provider_id} · {p.model}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    ) : null}
                    {compatibleProfiles.apiKeys.length > 0 ? (
                      <SelectGroup>
                        <SelectLabel>API keys</SelectLabel>
                        {compatibleProfiles.apiKeys.map((p) => (
                          <SelectItem key={p.id} value={p.id}>
                            {p.connection_name || p.provider_id} · {p.model}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    ) : null}
                  </SelectContent>
                </Select>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={
                    !activeProfileId ||
                    activeProfileId === session.profile_id ||
                    switchProfile.isPending
                  }
                  onClick={() => switchProfile.mutate(activeProfileId)}
                >
                  {switchProfile.isPending ? "Switching…" : "Switch model"}
                </Button>
              </div>
            </div>
          ) : null}

          <div>
            <Button
              type="button"
              disabled={startMutation.isPending}
              onClick={() => startMutation.mutate()}
            >
              {startMutation.isPending ? "Starting…" : "Start again"}
            </Button>
          </div>
        </section>
      ) : (
        <TranscriptView
          session={session}
          items={transcript.items}
          running={transcript.running}
          isLoading={transcript.isLoading}
          pendingPermission={replyPermission.isPending}
          onReplyPermission={(itemId, optionId) =>
            replyPermission.mutate({ itemId, optionId })
          }
        />
      )}

      <SessionPRDialog
        sessionId={session.id}
        open={prDialogOpen}
        onOpenChange={setPrDialogOpen}
      />
    </AdminPage>
  );
}
