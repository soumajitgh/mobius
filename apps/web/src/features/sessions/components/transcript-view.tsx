import { useEffect, useRef, useState } from "react";
import type { Session, SessionEvent } from "@mobius/api";
import { cn } from "cn";
import {
  AlertCircle,
  ArrowDown,
  CheckCircle2,
  ChevronRight,
  Circle,
  Loader2,
  Smartphone,
} from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { computeDiffStats } from "../diff-utils";
import type { TranscriptEntry } from "../hooks/use-session-transcript";
import { MarkdownContent } from "./markdown-content";
import { ToolDiffView } from "./tool-diff-view";

function toolKindLabel(kind: string | undefined): string {
  switch (kind) {
    case "read":
      return "Read";
    case "edit":
      return "Edit";
    case "delete":
      return "Delete";
    case "move":
      return "Move";
    case "search":
      return "Search";
    case "execute":
      return "Run";
    case "fetch":
      return "Fetch";
    case "think":
      return "Think";
    default:
      return "Tool";
  }
}

function toolStatusLabel(status: string | undefined): string {
  switch (status) {
    case "completed":
      return "Done";
    case "failed":
      return "Failed";
    case "in_progress":
    case "running":
      return "Running";
    default:
      return "Pending";
  }
}

function turnNote(stopReason: string | undefined): string {
  switch (stopReason) {
    case "cancelled":
      return "Turn stopped.";
    case "max_tokens":
      return "Turn stopped at token limit.";
    case "max_turn_requests":
      return "Turn stopped at step limit.";
    default:
      return "";
  }
}

function ToolCallItem({ tool }: { tool: NonNullable<SessionEvent["tool"]> }) {
  const contents = tool.content ?? [];
  const hasDiff = contents.some((c) => c.type === "diff");
  const [open, setOpen] = useState(hasDiff);

  let added = 0;
  let removed = 0;
  for (const c of contents) {
    if (c.type === "diff") {
      const stats = computeDiffStats(c.old_text, c.new_text);
      added += stats.added;
      removed += stats.removed;
    }
  }

  const kindLabel = toolKindLabel(tool.kind);
  const statusLabel = toolStatusLabel(tool.status);
  const title =
    tool.title?.trim() ||
    contents.find((c) => c.type === "diff" && c.path)?.path ||
    tool.locations?.[0] ||
    kindLabel;

  const statusColor =
    tool.status === "completed"
      ? "bg-status-ready"
      : tool.status === "failed"
        ? "bg-destructive"
        : "bg-status-building animate-status-pulse";

  const body = (
    <div className="mt-2 grid gap-2 pl-4">
      {tool.kind === "execute" && title ? (
        <pre className="overflow-x-auto rounded-lg border border-border bg-background px-3 py-2 font-mono text-xs text-foreground">
          <span className="text-muted-foreground select-none">$ </span>
          {title}
        </pre>
      ) : null}

      {tool.locations && tool.locations.length > 0 ? (
        <div className="flex flex-wrap gap-1.5">
          {tool.locations.map((loc) => (
            <code
              key={loc}
              className="rounded bg-secondary px-1.5 py-0.5 font-mono text-[0.7rem] text-muted-foreground"
            >
              {loc}
            </code>
          ))}
        </div>
      ) : null}

      {contents.map((c, idx) => {
        if (c.type === "diff") {
          return (
            <ToolDiffView
              key={idx}
              path={c.path}
              oldText={c.old_text}
              newText={c.new_text}
            />
          );
        }
        if (c.text) {
          return (
            <pre
              key={idx}
              className="max-h-72 overflow-auto rounded-lg border border-border bg-background p-3 font-mono text-xs whitespace-pre-wrap break-words text-muted-foreground"
            >
              {c.text}
            </pre>
          );
        }
        return null;
      })}
    </div>
  );

  const headerLine = (
    <>
      <span
        aria-hidden="true"
        className={cn("size-2 shrink-0 rounded-full", statusColor)}
      />
      <span className="shrink-0 text-xs font-medium text-foreground">
        {kindLabel}
      </span>
      <span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">
        {title}
      </span>
      {added > 0 || removed > 0 ? (
        <span className="flex shrink-0 items-center gap-1.5 font-mono text-xs tabular-nums">
          {added > 0 ? (
            <span className="text-status-ready">+{added}</span>
          ) : null}
          {removed > 0 ? (
            <span className="text-destructive">−{removed}</span>
          ) : null}
        </span>
      ) : null}
      <span className="shrink-0 text-[0.7rem] text-muted-foreground">
        {statusLabel}
      </span>
    </>
  );

  if (hasDiff) {
    return (
      <section className="rounded-xl border border-border bg-card/60 p-3">
        <header className="flex items-center gap-2">{headerLine}</header>
        {body}
      </section>
    );
  }

  return (
    <div className="rounded-xl border border-border/80 bg-card/40">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        className="flex w-full cursor-pointer items-center gap-2 px-3 py-2 text-left transition-colors hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring"
      >
        <ChevronRight
          className={cn(
            "size-3.5 shrink-0 text-muted-foreground transition-transform",
            open && "rotate-90",
          )}
          aria-hidden="true"
        />
        {headerLine}
      </button>
      {open ? <div className="px-3 pb-3">{body}</div> : null}
    </div>
  );
}

function PermissionItem({
  event,
  pendingAnswer,
  onReply,
}: {
  event: SessionEvent;
  pendingAnswer: boolean;
  onReply: (itemId: string, optionId: string) => void;
}) {
  const perm = event.permission;
  if (!perm) return null;

  const isPending = event.type === "permission_requested";
  const selectedOpt = perm.options.find((o) => o.id === perm.selected);
  const headline = event.tool?.title
    ? `The agent asks to run ${event.tool.title}`
    : "The agent asks before it continues";

  return (
    <section
      aria-label="Permission request"
      className={cn(
        "grid gap-3 rounded-xl border p-4",
        isPending
          ? "border-primary/50 bg-primary/5"
          : "border-border bg-card/60",
      )}
    >
      <h4 className="text-sm font-medium text-foreground">{headline}</h4>
      {event.tool ? <ToolCallItem tool={event.tool} /> : null}
      {isPending && event.item_id ? (
        <div className="flex flex-wrap items-center gap-2">
          {perm.options.map((option) => (
            <Button
              key={option.id}
              type="button"
              size="sm"
              variant={option.allows ? "default" : "outline"}
              disabled={pendingAnswer}
              onClick={() => onReply(event.item_id!, option.id)}
            >
              {option.name}
            </Button>
          ))}
        </div>
      ) : (
        <p className="text-xs text-muted-foreground">
          {selectedOpt
            ? `You answered: ${selectedOpt.name}`
            : "Not answered. The turn ended first."}
        </p>
      )}
    </section>
  );
}

function TranscriptRow({
  entry,
  pendingAnswer,
  onReplyPermission,
}: {
  entry: TranscriptEntry;
  pendingAnswer: boolean;
  onReplyPermission: (itemId: string, optionId: string) => void;
}) {
  const { event, streaming } = entry;

  switch (event.type) {
    case "user_message":
      return (
        <li className="flex justify-end">
          <div className="max-w-[85%] rounded-2xl rounded-br-sm bg-secondary px-4 py-2.5 text-sm whitespace-pre-wrap break-words text-foreground">
            {event.text}
          </div>
        </li>
      );

    case "agent_message":
      if (!event.text) return null;
      return (
        <li className="min-w-0">
          <MarkdownContent text={event.text} />
        </li>
      );

    case "agent_thought":
      if (!event.text) return null;
      return (
        <li className="min-w-0">
          <details
            open={Boolean(streaming)}
            className="rounded-xl border border-border/60 bg-card/40 px-3.5 py-2.5 text-xs text-muted-foreground"
          >
            <summary className="cursor-pointer font-medium select-none hover:text-foreground">
              Thinking
            </summary>
            <div className="mt-2 border-t border-border/60 pt-2">
              <MarkdownContent text={event.text} />
            </div>
          </details>
        </li>
      );

    case "tool_call":
      if (!event.tool) return null;
      return (
        <li className="min-w-0">
          <ToolCallItem tool={event.tool} />
        </li>
      );

    case "plan":
      if (!event.plan || event.plan.length === 0) return null;
      return (
        <li className="min-w-0">
          <section
            aria-label="Plan"
            className="grid gap-2 rounded-xl border border-border bg-card/60 p-3.5"
          >
            <h4 className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
              Plan
            </h4>
            <ol className="grid gap-1.5 text-sm">
              {event.plan.map((step, i) => (
                <li key={i} className="flex items-start gap-2">
                  {step.status === "completed" ? (
                    <CheckCircle2
                      className="mt-0.5 size-4 shrink-0 text-status-ready"
                      aria-hidden="true"
                    />
                  ) : step.status === "in_progress" ? (
                    <Loader2
                      className="mt-0.5 size-4 shrink-0 animate-spin text-status-building"
                      aria-hidden="true"
                    />
                  ) : (
                    <Circle
                      className="mt-0.5 size-4 shrink-0 text-muted-foreground/60"
                      aria-hidden="true"
                    />
                  )}
                  <span className="min-w-0 flex-1">{step.content}</span>
                </li>
              ))}
            </ol>
          </section>
        </li>
      );

    case "permission_requested":
    case "permission_resolved":
      return (
        <li className="min-w-0">
          <PermissionItem
            event={event}
            pendingAnswer={pendingAnswer}
            onReply={onReplyPermission}
          />
        </li>
      );

    case "profile_changed": {
      const label =
        event.profile?.name &&
        event.profile?.model &&
        event.profile.model !== event.profile.name
          ? `${event.profile.name} · ${event.profile.model}`
          : event.profile?.name || "another LLM profile";
      return (
        <li className="text-center text-xs text-muted-foreground">
          Switched to {label}. The next message runs on it.
        </li>
      );
    }

    case "approval_changed":
      return (
        <li className="text-center text-xs text-muted-foreground">
          {event.text === "ask"
            ? "The agent now asks before running commands or editing files."
            : "The agent now runs commands and edits files without asking."}
        </li>
      );

    case "turn_ended": {
      const note = turnNote(event.stop_reason);
      if (!note) return null;
      return (
        <li className="text-center text-xs text-muted-foreground">{note}</li>
      );
    }

    case "error":
      return (
        <li className="min-w-0">
          <Alert variant="destructive">
            <AlertCircle className="size-4" />
            <AlertTitle>The turn failed</AlertTitle>
            <AlertDescription>
              {event.text || "The harness stopped without saying why."}
            </AlertDescription>
          </Alert>
        </li>
      );

    default:
      return null;
  }
}

interface TranscriptViewProps {
  session: Session;
  items: TranscriptEntry[];
  running: boolean;
  isLoading: boolean;
  pendingPermission: boolean;
  onReplyPermission: (itemId: string, optionId: string) => void;
}

export function TranscriptView({
  session,
  items,
  running,
  isLoading,
  pendingPermission,
  onReplyPermission,
}: TranscriptViewProps) {
  const scrollEndRef = useRef<HTMLDivElement>(null);
  const [detached, setDetached] = useState(false);

  const mobileURL = `mobius://sessions/${encodeURIComponent(session.id)}`;

  useEffect(() => {
    function handleScroll() {
      const distFromBottom =
        document.documentElement.scrollHeight -
        (window.scrollY + window.innerHeight);
      setDetached(distFromBottom > 180);
    }
    window.addEventListener("scroll", handleScroll, { passive: true });
    return () => window.removeEventListener("scroll", handleScroll);
  }, []);

  useEffect(() => {
    if (!detached) {
      scrollEndRef.current?.scrollIntoView({ behavior: "smooth" });
    }
  }, [detached, items.length, running]);

  function jumpToLatest() {
    setDetached(false);
    scrollEndRef.current?.scrollIntoView({ behavior: "smooth" });
  }

  return (
    <section
      aria-label="Conversation"
      className="relative grid min-w-0 gap-5 pb-32"
    >
      {session.lifecycle === "starting" ? (
        <div
          role="status"
          aria-live="polite"
          className="grid gap-4 rounded-2xl border border-border bg-card p-6"
        >
          <div className="flex items-center gap-2.5 text-sm font-medium text-foreground">
            <span className="size-2.5 rounded-full bg-status-building animate-status-pulse" />
            <span>Starting session… Preparing {session.branch}</span>
          </div>
          <div className="grid gap-2">
            <div className="h-4 w-3/4 animate-pulse rounded bg-secondary" />
            <div className="h-4 w-1/2 animate-pulse rounded bg-secondary/70" />
          </div>
        </div>
      ) : isLoading ? (
        <div className="grid gap-3">
          <div className="h-14 animate-pulse rounded-xl bg-card" />
          <div className="h-24 animate-pulse rounded-xl bg-card" />
        </div>
      ) : items.length === 0 ? (
        <div className="grid justify-items-center gap-1.5 rounded-2xl border border-dashed border-border bg-card/40 px-6 py-12 text-center">
          <p className="font-medium text-foreground">No messages yet</p>
          <p className="max-w-md text-sm text-muted-foreground">
            Send the agent a message from the Mobius app. It works in its own
            isolated sandbox on{" "}
            <code className="font-mono text-xs text-foreground">
              {session.branch}
            </code>
            , and its messages, tool calls and edits show up here as it works.
          </p>
        </div>
      ) : (
        <ol
          role="log"
          aria-label="Transcript"
          aria-live="polite"
          className="grid min-w-0 gap-4"
        >
          {items.map((entry) => (
            <TranscriptRow
              key={entry.key}
              entry={entry}
              pendingAnswer={pendingPermission}
              onReplyPermission={onReplyPermission}
            />
          ))}
        </ol>
      )}

      {running ? (
        <p
          role="status"
          className="flex items-center gap-2 text-xs text-muted-foreground"
        >
          <span className="size-2 rounded-full bg-status-ready animate-status-pulse" />
          The agent is working…
        </p>
      ) : null}

      <div ref={scrollEndRef} />

      {detached ? (
        <div className="fixed right-6 bottom-28 z-20">
          <Button
            type="button"
            variant="secondary"
            size="sm"
            onClick={jumpToLatest}
            className="shadow-lg"
          >
            <ArrowDown className="size-3.5" aria-hidden="true" />
            Jump to latest
          </Button>
        </div>
      ) : null}

      {/* Read-only mobile hand-off bar */}
      <div
        role="note"
        className="sticky bottom-16 z-10 flex items-center gap-4 rounded-2xl border border-border bg-card/95 p-4 shadow-lg backdrop-blur md:bottom-4"
      >
        <div
          title={mobileURL}
          className="hidden size-16 shrink-0 rounded-lg bg-white p-1.5 sm:grid sm:place-items-center"
        >
          <QRCodeSVG
            value={mobileURL}
            size={52}
            level="M"
            bgColor="#ffffff"
            fgColor="#000000"
          />
        </div>
        <span
          aria-hidden="true"
          className="grid size-10 shrink-0 place-items-center rounded-xl bg-secondary text-muted-foreground sm:hidden"
        >
          <Smartphone className="size-5" />
        </span>
        <div className="min-w-0 flex-1 text-sm text-muted-foreground">
          <p className="font-medium text-foreground">
            This chat is read-only on the web.
          </p>
          <p className="mt-0.5 text-xs">
            <span className="hidden sm:inline">
              Scan with your phone’s camera to continue in the Mobius app.
            </span>
            <span className="sm:hidden">Use the Mobius app to continue.</span>
          </p>
        </div>
        <Button
          asChild
          size="sm"
          variant="outline"
          className="shrink-0 sm:hidden"
        >
          <a href={mobileURL}>Open app</a>
        </Button>
      </div>
    </section>
  );
}
