import assert from "node:assert/strict";
import test from "node:test";
import {
  matchCommandScore,
  rankCommands,
} from "../src/features/sessions/composer/command-ranking.ts";
import {
  buildFileTree,
  buildSuggestedFiles,
  flattenVisibleTree,
  searchWorkspaceEntries,
} from "../src/features/sessions/files/file-tree-model.ts";

test("rankCommands boosts compact on long sessions and review on dirty workspaces", () => {
  const commands = [
    { name: "init", description: "Initialize project guide" },
    { name: "compact", description: "Summarize conversation context" },
    {
      name: "review",
      description: "Review pending changes",
      input_hint: "target",
    },
    { name: "help", description: "Show available help" },
  ];

  const longSession = rankCommands(commands, [], {
    harnessKind: "claude",
    projectId: "proj1",
    transcriptLength: 24,
    changedFileCount: 0,
    now: 1_000_000,
  });
  assert.equal(longSession[0].command.name, "compact");
  assert.equal(longSession[0].badge, "Suggested");

  const dirtyWorkspace = rankCommands(commands, [], {
    harnessKind: "claude",
    projectId: "proj1",
    transcriptLength: 4,
    changedFileCount: 3,
    now: 1_000_000,
  });
  assert.equal(dirtyWorkspace[0].command.name, "review");
  assert.equal(dirtyWorkspace[0].badge, "Suggested");
});

test("rankCommands prioritizes project-scoped frecency with time decay and fuzzy search", () => {
  const now = 1_700_000_000_000;
  const commands = [
    { name: "compact", description: "Compact conversation" },
    { name: "clear", description: "Reset context" },
    { name: "code-review", description: "Audit changes" },
  ];
  const usage = [
    {
      harnessKind: "claude",
      projectId: "projA",
      commandName: "code-review",
      count: 4,
      frecency: 3.5,
      lastUsedAt: now - 60_000,
    },
    {
      harnessKind: "claude",
      projectId: "projB",
      commandName: "clear",
      count: 10,
      frecency: 4.0,
      lastUsedAt: now - 30 * 24 * 60 * 60 * 1000, // 30 days ago -> heavily decayed
    },
  ];

  const ranked = rankCommands(commands, usage, {
    harnessKind: "claude",
    projectId: "projA",
    transcriptLength: 4,
    changedFileCount: 0,
    now,
  });
  assert.equal(ranked[0].command.name, "code-review");
  assert.equal(ranked[0].badge, "Recent");

  const fuzzy = rankCommands(
    commands,
    usage,
    {
      harnessKind: "claude",
      projectId: "projA",
      transcriptLength: 4,
      changedFileCount: 0,
      now,
    },
    "/cmp",
  );
  assert.equal(fuzzy.length, 1);
  assert.equal(fuzzy[0].command.name, "compact");
  assert.ok(
    matchCommandScore(commands[0], "comp") >
      matchCommandScore(commands[0], "cmp"),
  );
});

test("buildFileTree compacts single-child folders and propagates git changes", () => {
  const files = [
    { path: "server/internal/runtime/runner/host.go", git_status: "modified" },
    { path: "server/internal/runtime/runner/acp.go" },
    { path: "README.md" },
  ];
  const { roots, folderPaths } = buildFileTree(files);
  assert.equal(roots.length, 2);
  assert.equal(roots[0].kind, "folder");
  assert.equal(roots[0].displayName, "server/internal/runtime/runner");
  assert.equal(roots[0].path, "server/internal/runtime/runner");
  assert.equal(roots[0].hasChanges, true);
  assert.equal(roots[1].kind, "file");
  assert.equal(roots[1].displayName, "README.md");
  assert.deepEqual(folderPaths, [
    "server",
    "server/internal",
    "server/internal/runtime",
    "server/internal/runtime/runner",
  ]);

  const collapsed = flattenVisibleTree(roots, new Set());
  assert.equal(collapsed.length, 2);

  const expanded = flattenVisibleTree(
    roots,
    new Set(["server/internal/runtime/runner"]),
  );
  assert.equal(expanded.length, 4);
  assert.equal(expanded[1].displayName, "acp.go");
  assert.equal(expanded[2].displayName, "host.go");
  assert.equal(expanded[2].depth, 1);
});

test("buildSuggestedFiles ranks transcript edits above reads and repo history", () => {
  const files = [
    { path: "src/a.ts", recent_rank: 1, modified_at: "2026-12-14T10:00:00Z" },
    { path: "src/b.ts", git_status: "modified" },
    { path: "src/c.ts" },
  ];
  const tools = [
    { kind: "read", locations: ["/workspace/src/a.ts"] },
    { kind: "edit", locations: ["/workspace/src/c.ts"] },
  ];
  const suggested = buildSuggestedFiles(files, tools, [
    { path: "src/b.ts", status: "modified" },
  ]);
  assert.equal(suggested[0].path, "src/c.ts");
  assert.equal(suggested[0].reason, "Edited in session");
  assert.equal(suggested[1].path, "src/b.ts");
  assert.equal(suggested[1].reason, "Modified");
});

test("searchWorkspaceEntries matches both files and folders", () => {
  const files = [
    { path: "mobile/src/features/sessions/composer/session-composer.tsx" },
    { path: "server/internal/runtime/runner/host.go" },
  ];
  const { folderPaths } = buildFileTree(files);
  const res = searchWorkspaceEntries(files, folderPaths, "sessions");
  assert.ok(
    res.some(
      (r) =>
        r.kind === "directory" && r.path === "mobile/src/features/sessions",
    ),
  );
  assert.ok(
    res.some(
      (r) =>
        r.kind === "file" &&
        r.path === "mobile/src/features/sessions/composer/session-composer.tsx",
    ),
  );
});
