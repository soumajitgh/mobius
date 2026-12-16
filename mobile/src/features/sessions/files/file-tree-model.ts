export type WorkspaceFileEntry = {
  path: string;
  size?: number;
  git_status?: "modified" | "added" | "untracked" | "renamed" | "deleted";
  modified_at?: string;
  recent_rank?: number;
};

export type WorkspaceReference = {
  path: string;
  kind: "file" | "directory";
};

export type FileTreeNode = {
  kind: "folder" | "file";
  /** Relative workspace path (no leading or trailing slash). */
  path: string;
  /** Display label; folders may compact single-child chains like "src/core/api". */
  displayName: string;
  gitStatus?: WorkspaceFileEntry["git_status"];
  hasChanges?: boolean;
  size?: number;
  children?: FileTreeNode[];
};

export type FlattenedTreeRow = {
  kind: "folder" | "file";
  path: string;
  displayName: string;
  depth: number;
  expanded: boolean;
  gitStatus?: WorkspaceFileEntry["git_status"];
  hasChanges: boolean;
  size?: number;
};

export type SuggestedReason =
  | "Edited in session"
  | "Read in session"
  | "Modified"
  | "Added"
  | "Untracked"
  | "Recent";

export type SuggestedFile = {
  path: string;
  name: string;
  dir: string;
  reason: SuggestedReason;
  gitStatus?: WorkspaceFileEntry["git_status"];
  score: number;
};

export type SearchResultEntry = {
  path: string;
  kind: "file" | "directory";
  name: string;
  dir: string;
  gitStatus?: WorkspaceFileEntry["git_status"];
  score: number;
};

type MutableFolder = {
  path: string;
  name: string;
  folders: Map<string, MutableFolder>;
  files: WorkspaceFileEntry[];
};

function splitPath(p: string): { name: string; dir: string } {
  const slash = p.lastIndexOf("/");
  if (slash < 0) return { name: p, dir: "" };
  return { name: p.slice(slash + 1), dir: p.slice(0, slash) };
}

/**
 * Normalizes a tool location (which may carry a `/workspace/` prefix) to a
 * relative workspace path.
 */
export function normalizeWorkspaceLocation(raw: string): string {
  let p = raw.trim().replaceAll("\\", "/");
  if (p.startsWith("/workspace/")) {
    p = p.slice("/workspace/".length);
  }
  p = p.replace(/^\.\//, "").replace(/\/+$/, "");
  if (!p || p.startsWith("/") || p.startsWith("..")) return "";
  return p;
}

/**
 * Builds a VS Code-style sorted tree from flat workspace file paths.
 * Folders sort before files alphabetically, single-child folder chains are
 * compacted (e.g. `server/internal/runtime/runner`), and ancestor folders propagate
 * `hasChanges` whenever any descendant has a Git status.
 */
export function buildFileTree(files: readonly WorkspaceFileEntry[]): {
  roots: FileTreeNode[];
  folderPaths: string[];
} {
  const root: MutableFolder = {
    path: "",
    name: "",
    folders: new Map(),
    files: [],
  };
  const allFolders = new Set<string>();

  for (const file of files) {
    const clean = file.path.replace(/^\/+|\/+$/g, "");
    if (!clean) continue;
    const parts = clean.split("/");
    let cur = root;
    let accum = "";
    for (let i = 0; i < parts.length - 1; i++) {
      const seg = parts[i];
      accum = accum ? `${accum}/${seg}` : seg;
      allFolders.add(accum);
      let next = cur.folders.get(seg);
      if (!next) {
        next = { path: accum, name: seg, folders: new Map(), files: [] };
        cur.folders.set(seg, next);
      }
      cur = next;
    }
    cur.files.push({ ...file, path: clean });
  }

  function convertFolder(folder: MutableFolder): FileTreeNode {
    // Compact single-child directory chains like VS Code's compactFolders.
    let current = folder;
    const labels = [folder.name];
    while (current.files.length === 0 && current.folders.size === 1) {
      const onlyChild = current.folders.values().next().value;
      if (!onlyChild) break;
      labels.push(onlyChild.name);
      current = onlyChild;
    }

    const childFolders = Array.from(current.folders.values())
      .sort((a, b) => a.name.localeCompare(b.name))
      .map(convertFolder);

    const childFiles: FileTreeNode[] = [...current.files]
      .sort((a, b) =>
        splitPath(a.path).name.localeCompare(splitPath(b.path).name),
      )
      .map((f) => ({
        kind: "file",
        path: f.path,
        displayName: splitPath(f.path).name,
        gitStatus: f.git_status,
        hasChanges: Boolean(f.git_status),
        size: f.size,
      }));

    const children = [...childFolders, ...childFiles];
    const hasChanges = children.some((c) => Boolean(c.hasChanges));
    return {
      kind: "folder",
      path: current.path,
      displayName: labels.join("/"),
      hasChanges,
      children,
    };
  }

  const rootFolders = Array.from(root.folders.values())
    .sort((a, b) => a.name.localeCompare(b.name))
    .map(convertFolder);

  const rootFiles: FileTreeNode[] = [...root.files]
    .sort((a, b) =>
      splitPath(a.path).name.localeCompare(splitPath(b.path).name),
    )
    .map((f) => ({
      kind: "file",
      path: f.path,
      displayName: splitPath(f.path).name,
      gitStatus: f.git_status,
      hasChanges: Boolean(f.git_status),
      size: f.size,
    }));

  return {
    roots: [...rootFolders, ...rootFiles],
    folderPaths: Array.from(allFolders).sort((a, b) => a.localeCompare(b)),
  };
}

/**
 * Flattens visible tree nodes according to the set of expanded folder paths so
 * React Native can render large trees smoothly inside a virtualized FlatList.
 */
export function flattenVisibleTree(
  roots: readonly FileTreeNode[],
  expandedPaths: ReadonlySet<string>,
): FlattenedTreeRow[] {
  const out: FlattenedTreeRow[] = [];
  function walk(nodes: readonly FileTreeNode[], depth: number) {
    for (const node of nodes) {
      const expanded = node.kind === "folder" && expandedPaths.has(node.path);
      out.push({
        kind: node.kind,
        path: node.path,
        displayName: node.displayName,
        depth,
        expanded,
        gitStatus: node.gitStatus,
        hasChanges: Boolean(node.hasChanges),
        size: node.size,
      });
      if (expanded && node.children) {
        walk(node.children, depth + 1);
      }
    }
  }
  walk(roots, 0);
  return out;
}

export type TranscriptToolSignal = {
  kind?: string;
  locations?: readonly string[];
};

export type ChangedFileSignal = {
  path: string;
  status?: string;
};

/**
 * Builds the intelligent Suggested tab by ranking recently edited and touched
 * files from three live signals:
 *  1. Files edited or read in recent tool calls in this session's transcript
 *  2. Working-tree modifications (diff vs base branch / git status)
 *  3. Recent commits and newest workspace modification times
 */
export function buildSuggestedFiles(
  files: readonly WorkspaceFileEntry[],
  transcriptTools: readonly TranscriptToolSignal[],
  changedFiles: readonly ChangedFileSignal[],
  limit = 30,
): SuggestedFile[] {
  const fileByPath = new Map<string, WorkspaceFileEntry>();
  for (const f of files) {
    fileByPath.set(f.path, f);
  }

  const candidates = new Map<
    string,
    {
      score: number;
      reason: SuggestedReason;
      gitStatus?: WorkspaceFileEntry["git_status"];
    }
  >();

  const bump = (
    path: string,
    scoreDelta: number,
    reason: SuggestedReason,
    gitStatus?: WorkspaceFileEntry["git_status"],
  ) => {
    const prev = candidates.get(path);
    if (!prev) {
      candidates.set(path, { score: scoreDelta, reason, gitStatus });
      return;
    }
    const keepReason =
      prev.reason === "Edited in session"
        ? prev.reason
        : reason === "Edited in session"
          ? reason
          : prev.score >= scoreDelta
            ? prev.reason
            : reason;
    candidates.set(path, {
      score: prev.score + scoreDelta,
      reason: keepReason,
      gitStatus: prev.gitStatus ?? gitStatus,
    });
  };

  // 1. Transcript tool calls (newest tool calls carry highest weight).
  const totalTools = transcriptTools.length;
  for (let i = totalTools - 1; i >= 0; i--) {
    const tool = transcriptTools[i];
    if (!tool.locations?.length) continue;
    const recencyWeight = 1 + (i + 1) / Math.max(1, totalTools);
    const isEdit =
      tool.kind === "edit" || tool.kind === "move" || tool.kind === "delete";
    for (const loc of tool.locations) {
      const clean = normalizeWorkspaceLocation(loc);
      if (!clean) continue;
      if (fileByPath.size > 0 && !fileByPath.has(clean)) continue;
      const meta = fileByPath.get(clean);
      bump(
        clean,
        (isEdit ? 120 : 55) * recencyWeight,
        isEdit ? "Edited in session" : "Read in session",
        meta?.git_status,
      );
    }
  }

  // 2. Active session diff / working tree changes.
  for (const ch of changedFiles) {
    const clean = normalizeWorkspaceLocation(ch.path);
    if (!clean) continue;
    const status = (ch.status ?? fileByPath.get(clean)?.git_status) as
      WorkspaceFileEntry["git_status"] | undefined;
    const reason: SuggestedReason =
      status === "added"
        ? "Added"
        : status === "untracked"
          ? "Untracked"
          : "Modified";
    bump(clean, 100, reason, status ?? "modified");
  }

  // 3. Git status, recent commits, and newest mtimes from workspace listing.
  const mtimeSorted = [...files]
    .filter((f) => Boolean(f.modified_at))
    .sort((a, b) => (b.modified_at ?? "").localeCompare(a.modified_at ?? ""));
  const mtimeRank = new Map<string, number>();
  for (let i = 0; i < Math.min(25, mtimeSorted.length); i++) {
    mtimeRank.set(mtimeSorted[i].path, i + 1);
  }

  for (const f of files) {
    if (f.git_status && f.git_status !== "deleted") {
      const reason: SuggestedReason =
        f.git_status === "added"
          ? "Added"
          : f.git_status === "untracked"
            ? "Untracked"
            : "Modified";
      bump(f.path, 85, reason, f.git_status);
    }
    if (f.recent_rank && f.recent_rank > 0) {
      bump(
        f.path,
        Math.max(12, 48 - f.recent_rank * 2),
        "Recent",
        f.git_status,
      );
    }
    const mr = mtimeRank.get(f.path);
    if (mr) {
      bump(f.path, Math.max(5, 30 - mr), "Recent", f.git_status);
    }
  }

  return Array.from(candidates.entries())
    .map(([path, info]) => {
      const { name, dir } = splitPath(path);
      return {
        path,
        name,
        dir,
        reason: info.reason,
        gitStatus: info.gitStatus,
        score: info.score,
      };
    })
    .sort((a, b) => {
      if (b.score !== a.score) return b.score - a.score;
      return a.path.localeCompare(b.path);
    })
    .slice(0, limit);
}

function fuzzyPathScore(path: string, name: string, query: string): number {
  const lowerName = name.toLowerCase();
  const lowerPath = path.toLowerCase();

  if (lowerName === query) return 1000;
  if (lowerName.startsWith(query))
    return 750 - Math.min(150, lowerName.length - query.length);
  const nameIdx = lowerName.indexOf(query);
  if (nameIdx > 0) return 550 - nameIdx * 3;
  const pathIdx = lowerPath.indexOf(query);
  if (pathIdx >= 0) return 380 - pathIdx;

  // Subsequence fuzzy match across full path (VS Code Quick Open style).
  let qi = 0;
  let consecutive = 0;
  let maxConsecutive = 0;
  let boundaryHits = 0;
  for (let i = 0; i < lowerPath.length && qi < query.length; i++) {
    if (lowerPath[i] === query[qi]) {
      if (
        i === 0 ||
        lowerPath[i - 1] === "/" ||
        lowerPath[i - 1] === "-" ||
        lowerPath[i - 1] === "_" ||
        lowerPath[i - 1] === "."
      ) {
        boundaryHits++;
      }
      qi++;
      consecutive++;
      if (consecutive > maxConsecutive) maxConsecutive = consecutive;
    } else {
      consecutive = 0;
    }
  }
  if (qi < query.length) return 0;
  return (
    120 +
    maxConsecutive * 18 +
    boundaryHits * 16 -
    Math.min(100, lowerPath.length)
  );
}

/**
 * Performs VS Code Quick Open-style fuzzy search across both files and folders.
 */
export function searchWorkspaceEntries(
  files: readonly WorkspaceFileEntry[],
  folderPaths: readonly string[],
  rawQuery: string,
  limit = 80,
): SearchResultEntry[] {
  const query = rawQuery.trim().toLowerCase().replace(/^@+/, "");
  if (!query) return [];

  const results: SearchResultEntry[] = [];

  for (const f of files) {
    const { name, dir } = splitPath(f.path);
    const score = fuzzyPathScore(f.path, name, query);
    if (score > 0) {
      results.push({
        path: f.path,
        kind: "file",
        name,
        dir,
        gitStatus: f.git_status,
        score: score + (f.git_status ? 15 : 0),
      });
    }
  }

  for (const folder of folderPaths) {
    const { name, dir } = splitPath(folder);
    const score = fuzzyPathScore(folder, name, query);
    if (score > 0) {
      results.push({
        path: folder,
        kind: "directory",
        name,
        dir,
        score: score - 5,
      });
    }
  }

  results.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score;
    return a.path.localeCompare(b.path);
  });
  return results.slice(0, limit);
}
