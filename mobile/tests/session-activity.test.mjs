import assert from "node:assert/strict";
import test from "node:test";
import { activityRows } from "../src/features/sessions/conversation/activity.ts";
import {
  EMPTY_TRANSCRIPT,
  foldTranscriptEvents,
} from "../src/features/sessions/conversation/transcript.ts";

const calls = [
  "completed",
  "completed",
  "completed",
  "failed",
  "in_progress",
  "completed",
].map((status, i) => ({
  id: String(i),
  kind: "tool",
  text: "",
  tool: { status, title: "Read file", locations: ["src/" + i] },
}));

test("compact mode groups only consecutive completed calls", () => {
  const rows = activityRows(calls, "", true);
  assert.deepEqual(
    rows.map((row) => row.kind),
    ["group", "tool", "tool", "tool"],
  );
  assert.deepEqual(
    rows[0].tools,
    calls.slice(0, 3).map((item) => item.tool),
  );
  assert.deepEqual(activityRows(calls, "", false), calls);
});

test("search reveals individual calls, plan steps and diff text", () => {
  const plan = {
    kind: "plan",
    text: "",
    plan: [{ content: "Verify the fix" }],
  };
  const patch = {
    kind: "tool",
    text: "",
    tool: { content: [{ new_text: "verify()" }] },
  };
  assert.deepEqual(activityRows(calls, " SRC/1 ", true), [calls[1]]);
  assert.deepEqual(activityRows([...calls, plan, patch], "verify", true), [
    plan,
    patch,
  ]);
});

test("approval stays out of the transcript until resolved, and the timer follows the turn", () => {
  const permission = {
    item_id: "request",
    permission: { options: [{ id: "allow", name: "Allow once" }] },
  };
  const state = foldTranscriptEvents(EMPTY_TRANSCRIPT, [
    { type: "turn_started", seq: 1, time: "2026-12-13T01:00:00Z" },
    { ...permission, type: "permission_requested", seq: 2 },
  ]);
  assert.equal(state.turnStartedAt, "2026-12-13T01:00:00Z");
  assert.equal(state.items[0].permissionPending, true);
  assert.deepEqual(activityRows(state.items, "", true), []);
  const end = foldTranscriptEvents(state, [
    { ...permission, type: "permission_resolved", seq: 3 },
    { type: "turn_ended", seq: 4 },
  ]);
  assert.equal(end.turnStartedAt, undefined);
  assert.equal(activityRows(end.items, "", true)[0].permissionPending, false);
});
