import assert from "node:assert/strict";
import test from "node:test";
import { taskGroups, taskColumn } from "../src/features/tasks/model.ts";

test("task board preserves FIFO and keeps approvals in progress", () => {
  const input = [
    "running",
    "queued",
    "approval",
    "queued",
    "done",
    "cancelled",
    "failed",
  ].map((status, id) => ({ status, id }));
  const groups = taskGroups(input);
  assert.deepEqual(
    groups.queue.map((t) => t.id),
    [1, 3],
  );
  assert.deepEqual(
    groups.running.map((t) => t.id),
    [0, 2],
  );
  assert.deepEqual(
    groups.history.map((t) => t.id),
    [4, 5, 6],
  );
  assert.equal(taskColumn("failed"), "history");
});
test("empty board keeps every filter available", () => {
  assert.deepEqual(taskGroups([]), { queue: [], running: [], history: [] });
});
