import { useMemo } from "react";
import { diffLines } from "diff";
import { cn } from "cn";

const MAX_DIFF_LINES = 240;

interface DiffEntry {
  op: "context" | "add" | "remove" | "gap";
  text: string;
}

function buildCompactDiff(
  oldText: string,
  newText: string,
): { lines: DiffEntry[]; truncated: boolean } {
  const parts = diffLines(oldText, newText);
  const raw: DiffEntry[] = [];

  for (const part of parts) {
    const op: DiffEntry["op"] = part.added
      ? "add"
      : part.removed
        ? "remove"
        : "context";
    const split = part.value.split("\n");
    if (split.length > 0 && split[split.length - 1] === "") {
      split.pop();
    }
    if (op === "context" && split.length > 7) {
      for (const line of split.slice(0, 3)) {
        raw.push({ op: "context", text: line });
      }
      raw.push({ op: "gap", text: `… ${split.length - 6} unchanged lines …` });
      for (const line of split.slice(-3)) {
        raw.push({ op: "context", text: line });
      }
    } else {
      for (const line of split) {
        raw.push({ op, text: line });
      }
    }
  }

  if (raw.length > MAX_DIFF_LINES) {
    return { lines: raw.slice(0, MAX_DIFF_LINES), truncated: true };
  }
  return { lines: raw, truncated: false };
}

interface ToolDiffViewProps {
  path?: string;
  oldText?: string;
  newText?: string;
}

export function ToolDiffView({ path, oldText, newText }: ToolDiffViewProps) {
  const { lines, truncated } = useMemo(
    () => buildCompactDiff(oldText ?? "", newText ?? ""),
    [oldText, newText],
  );
  const isNewFile = !oldText;

  return (
    <div className="overflow-hidden rounded-lg border border-border bg-background">
      {path ? (
        <div className="flex items-center justify-between gap-2 border-b border-border bg-card px-3 py-1.5 font-mono text-xs text-muted-foreground">
          <span className="truncate">{path}</span>
          {isNewFile ? (
            <span className="shrink-0 text-[0.65rem] font-medium text-status-ready">
              new file
            </span>
          ) : null}
        </div>
      ) : null}

      <div className="max-h-96 overflow-auto font-mono text-xs leading-5">
        {lines.map((line, idx) => (
          <div
            key={idx}
            className={cn(
              "flex whitespace-pre-wrap break-all px-3",
              line.op === "add" && "bg-status-ready/10 text-status-ready",
              line.op === "remove" && "bg-destructive/12 text-destructive",
              line.op === "gap" &&
                "bg-secondary/40 py-0.5 text-center text-[0.7rem] text-muted-foreground",
              line.op === "context" && "text-muted-foreground",
            )}
          >
            {line.op !== "gap" ? (
              <span
                aria-hidden="true"
                className="mr-2 w-3 shrink-0 select-none opacity-75"
              >
                {line.op === "add" ? "+" : line.op === "remove" ? "−" : " "}
              </span>
            ) : null}
            <span className="min-w-0 flex-1">{line.text || " "}</span>
          </div>
        ))}
        {truncated ? (
          <div className="border-t border-border bg-card px-3 py-1.5 text-xs text-muted-foreground">
            Diff truncated for display.
          </div>
        ) : null}
      </div>
    </div>
  );
}
