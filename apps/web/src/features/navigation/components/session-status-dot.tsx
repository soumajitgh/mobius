import type { SessionLifecycle } from "@mobius/api";
import { cn } from "cn";
import { sessionStatusLabel } from "@/lib/format";

interface SessionStatusDotProps {
  lifecycle: SessionLifecycle;
  className?: string;
}

export function SessionStatusDot({
  lifecycle,
  className,
}: SessionStatusDotProps) {
  const label = sessionStatusLabel(lifecycle);

  return (
    <span
      data-status={lifecycle}
      title={label}
      aria-hidden="true"
      className={cn(
        "inline-block size-2 shrink-0 rounded-full",
        lifecycle === "starting" && "bg-status-building animate-status-pulse",
        lifecycle === "working" &&
          "bg-status-ready shadow-[0_0_0_3px_color-mix(in_oklch,var(--status-ready)_25%,transparent)] animate-status-pulse",
        lifecycle === "live" && "bg-status-ready",
        lifecycle === "idle" &&
          "border-[1.5px] border-muted-foreground bg-transparent",
        lifecycle === "failed" && "bg-destructive",
        className,
      )}
    />
  );
}
