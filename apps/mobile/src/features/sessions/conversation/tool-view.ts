import type { SessionToolCall } from "./transcript";

// Mirrors server/internal/transport/web/chat.go and diff.go so a tool call reads the
// same on the phone as in the web dashboard.

/** Larger edits show the old and new text whole instead of the changed lines. */
const DIFF_CELLS = 250_000;
/** Unchanged lines kept around each change. */
const DIFF_CONTEXT = 3;
/** Most lines one diff shows. */
const MAX_DIFF_LINES = 400;

export type DiffOp = "context" | "add" | "remove" | "gap";
export type DiffLine = { op: DiffOp; text: string };

export type ToolOutput =
  | {
      type: "diff";
      path: string;
      lines: DiffLine[];
      newFile: boolean;
      truncated: boolean;
    }
  | { type: "text"; text: string; terminal: boolean; truncated: boolean };

export type ToolView = {
  kind: string;
  kindLabel: string;
  title: string;
  status: string;
  statusLabel: string;
  locations: string[];
  outputs: ToolOutput[];
  added: number;
  removed: number;
};

export function toolKindLabel(kind?: string): string {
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
    case "think":
      return "Think";
    case "fetch":
      return "Fetch";
  }
  return "Tool";
}

export function toolStatusLabel(status?: string): string {
  switch (status) {
    case "pending":
      return "Waiting";
    case "in_progress":
      return "Running";
    case "completed":
      return "Done";
    case "failed":
      return "Failed";
  }
  return "Unknown";
}

function splitLines(s?: string): string[] {
  if (!s) return [];
  return s.replace(/\n$/, "").split("\n");
}

/** Folds runs of unchanged lines far from any change. */
function trimContext(lines: DiffLine[]): DiffLine[] {
  const near = new Array<boolean>(lines.length).fill(false);
  lines.forEach((l, i) => {
    if (l.op === "context") return;
    const end = Math.min(lines.length - 1, i + DIFF_CONTEXT);
    for (let k = Math.max(0, i - DIFF_CONTEXT); k <= end; k++) near[k] = true;
  });
  const out: DiffLine[] = [];
  let hidden = 0;
  const flush = () => {
    if (hidden > 0) {
      out.push({ op: "gap", text: `${hidden} unchanged lines` });
      hidden = 0;
    }
  };
  lines.forEach((l, i) => {
    if (l.op === "context" && !near[i]) {
      hidden++;
      return;
    }
    flush();
    out.push(l);
  });
  if (out.length > 0) flush();
  return out;
}

function capLines(lines: DiffLine[]): [DiffLine[], boolean] {
  if (lines.length <= MAX_DIFF_LINES) return [lines, false];
  return [lines.slice(0, MAX_DIFF_LINES), true];
}

/**
 * The changed lines of an edit with a little context, and whether lines
 * were left out to keep it short.
 */
export function diffLines(oldText?: string, newText?: string) {
  const a = splitLines(oldText);
  const b = splitLines(newText);
  const lines: DiffLine[] = [];
  if (a.length * b.length > DIFF_CELLS) {
    for (const text of a) lines.push({ op: "remove", text });
    for (const text of b) lines.push({ op: "add", text });
    return capLines(lines);
  }
  // common[i][j] is the length of the longest common subsequence of a[i:]
  // and b[j:].
  const common = Array.from(
    { length: a.length + 1 },
    () => new Int32Array(b.length + 1),
  );
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      common[i][j] =
        a[i] === b[j]
          ? common[i + 1][j + 1] + 1
          : Math.max(common[i + 1][j], common[i][j + 1]);
    }
  }
  let i = 0;
  let j = 0;
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      lines.push({ op: "context", text: a[i] });
      i++;
      j++;
    } else if (
      // Removed lines come before the lines that replace them, as in Git.
      i < a.length &&
      (j === b.length || common[i + 1][j] >= common[i][j + 1])
    ) {
      lines.push({ op: "remove", text: a[i] });
      i++;
    } else {
      lines.push({ op: "add", text: b[j] });
      j++;
    }
  }
  return capLines(trimContext(lines));
}

/**
 * What a tool call's line shows beside its kind. Harnesses often title a
 * read or an edit with only the tool's name; the file it touches says more,
 * and a command shows itself.
 */
function titleFor(tool: SessionToolCall, view: ToolView): string {
  const title = (tool.title ?? "").trim();
  const lower = title.toLowerCase();
  if (
    title &&
    lower !== (tool.kind ?? "").toLowerCase() &&
    lower !== view.kindLabel.toLowerCase()
  ) {
    return title;
  }
  for (const out of view.outputs) {
    if (out.type === "diff" && out.path) return out.path;
  }
  if (tool.locations?.[0]) return tool.locations[0];
  return title || view.kindLabel;
}

export function toolView(tool: SessionToolCall): ToolView {
  const view: ToolView = {
    kind: tool.kind ?? "",
    kindLabel: toolKindLabel(tool.kind),
    title: "",
    status: tool.status ?? "",
    statusLabel: toolStatusLabel(tool.status),
    locations: [],
    outputs: [],
    added: 0,
    removed: 0,
  };
  // A diff names its own file.
  const diffed = new Set(
    (tool.content ?? [])
      .filter((c) => c.type === "diff")
      .map((c) => c.path ?? ""),
  );
  for (const path of tool.locations ?? []) {
    if (!diffed.has(path)) view.locations.push(path);
  }
  for (const c of tool.content ?? []) {
    if (c.type === "diff") {
      const [lines, cut] = diffLines(c.old_text, c.new_text);
      for (const l of lines) {
        if (l.op === "add") view.added++;
        else if (l.op === "remove") view.removed++;
      }
      view.outputs.push({
        type: "diff",
        path: c.path ?? "",
        lines,
        newFile: !c.old_text,
        truncated: cut,
      });
    } else if (c.text) {
      view.outputs.push({
        type: "text",
        text: c.text,
        terminal: c.type === "terminal",
        truncated: Boolean(c.truncated),
      });
    }
  }
  view.title = titleFor(tool, view);
  // The line already names the file it shows.
  view.locations = view.locations.filter((path) => path !== view.title);
  return view;
}
