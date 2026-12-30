import assert from "node:assert/strict";
import test from "node:test";
import {
  dateGroup,
  groupSessions,
  sessionClock,
  sessionListState,
  sessionTime,
} from "../src/features/projects/lib/session-list.ts";

const now = new Date(2026, 11, 13, 0, 5).getTime();
const today = new Date(2026, 11, 13, 0, 1).toISOString();
const yesterday = new Date(2026, 11, 12, 23, 58).toISOString();
const older = new Date(2026, 11, 9, 16).toISOString();

test("local calendar boundaries split sessions only minutes apart", () => {
  assert.equal(dateGroup(today, now), "Today");
  assert.equal(dateGroup(yesterday, now), "Yesterday");
  assert.equal(
    dateGroup(today, new Date(2026, 11, 14, 0, 1).getTime()),
    "Yesterday",
  );
  assert.notEqual(dateGroup(older, now), "Yesterday");
  assert.equal(dateGroup("bad", now), "Earlier");
  assert.equal(sessionClock("bad"), "");
  assert.ok(sessionClock(today));
});

test("day sections preserve server order and follow the selected timestamp", () => {
  const sessions = [
    { id: "a", created_at: older, updated_at: today },
    { id: "b", created_at: yesterday, updated_at: yesterday },
    { id: "c", created_at: yesterday, updated_at: yesterday },
  ];
  const recent = groupSessions(sessions, "recent", now);
  assert.deepEqual(
    recent.map((s) => s.title),
    ["Today", "Yesterday"],
  );
  assert.deepEqual(
    recent[1].data.map((s) => s.id),
    ["b", "c"],
  );
  assert.equal(sessionTime(sessions[0], "newest"), older);
  assert.equal(sessionTime(sessions[0], "oldest"), older);
  assert.equal(
    groupSessions(sessions, "oldest", now)[0].title,
    dateGroup(older, now),
  );
  assert.deepEqual(groupSessions([], "recent", now), []);
});

const state = (props) =>
  sessionListState({
    offline: false,
    count: 0,
    pending: false,
    error: false,
    placeholder: false,
    searching: false,
    filtered: false,
    ...props,
  });

test("first loads, searches, filters and failures have distinct recovery states", () => {
  assert.equal(state({}), "empty");
  assert.equal(state({ pending: true }), "loading");
  assert.equal(state({ placeholder: true, searching: true }), "loading");
  assert.equal(state({ searching: true, filtered: true }), "noMatches");
  assert.equal(state({ filtered: true }), "filtered");
  assert.equal(state({ error: true, searching: true }), "error");
});
test("cached sessions remain visible during refresh, pagination failure and loss of connectivity", () => {
  assert.equal(state({ count: 2, error: true }), "rows");
  assert.equal(state({ count: 2, placeholder: true }), "rows");
  assert.equal(state({ count: 2, offline: true }), "rows");
  assert.equal(state({ offline: true, pending: true }), "offline");
  assert.equal(
    state({ count: 2, offline: true, placeholder: true }),
    "offline",
  );
});
