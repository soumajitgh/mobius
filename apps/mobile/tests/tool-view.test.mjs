import assert from "node:assert/strict";
import test from "node:test";
import {
  diffLines,
  toolView,
} from "../src/features/sessions/conversation/tool-view.ts";

test("an edit shows changed lines with context and folds the rest", () => {
  const before = Array.from({ length: 12 }, (_, i) => `line ${i}`);
  const after = [...before];
  after[10] = "changed";
  const [lines, cut] = diffLines(before.join("\n"), after.join("\n") + "\n");
  assert.equal(cut, false);
  assert.deepEqual(lines[0], { op: "gap", text: "7 unchanged lines" });
  assert.deepEqual(
    lines.filter((l) => l.op !== "context" && l.op !== "gap"),
    [
      { op: "remove", text: "line 10" },
      { op: "add", text: "changed" },
    ],
  );
  assert.equal(lines.at(-1).text, "line 11");
});

test("a tool line names the file when the title is only the tool's name", () => {
  const view = toolView({
    kind: "edit",
    title: "Edit",
    status: "completed",
    locations: ["README.md", "docs/a.md"],
    content: [
      { type: "diff", path: "README.md", old_text: "a\nb", new_text: "a\nc" },
    ],
  });
  assert.equal(view.kindLabel, "Edit");
  assert.equal(view.title, "README.md");
  assert.deepEqual(view.locations, ["docs/a.md"]);
  assert.equal(view.added, 1);
  assert.equal(view.removed, 1);
  assert.equal(view.outputs[0].newFile, false);
});

test("a command keeps its own title and text output", () => {
  const view = toolView({
    kind: "execute",
    title: "git push -u origin main",
    status: "failed",
    content: [{ type: "terminal", text: "rejected", truncated: true }],
  });
  assert.equal(view.kindLabel, "Run");
  assert.equal(view.statusLabel, "Failed");
  assert.equal(view.title, "git push -u origin main");
  assert.deepEqual(view.outputs, [
    { type: "text", text: "rejected", terminal: true, truncated: true },
  ]);
});
