import assert from "node:assert/strict";
import test from "node:test";
import {
  projectDate,
  visibleProjects,
} from "../src/features/projects/lib/project-controls.ts";
import { nearestSample } from "../src/features/monitoring/sample-time.ts";
import { visibleSandboxes } from "../src/features/monitoring/sandbox-filter.ts";
import { monitoringStatus } from "../src/features/monitoring/monitoring-status.ts";

test("project dates match the API activity order and creation sorts", () => {
  const p = {
    created_at: "2026-12-01",
    updated_at: "2026-12-11",
    last_activity_at: "2026-12-12",
  };
  assert.equal(projectDate(p, "recent"), p.last_activity_at);
  assert.equal(
    projectDate({ ...p, last_activity_at: null }, "recent"),
    p.updated_at,
  );
  assert.equal(
    projectDate({ ...p, last_activity_at: p.created_at }, "recent"),
    p.updated_at,
  );
  assert.equal(projectDate(p, "newest"), p.created_at);
  assert.equal(projectDate(p, "oldest"), p.created_at);
  assert.equal(projectDate(p, "name"), null);
  assert.equal(projectDate(p, "sessions"), null);
});

test("project search respects the current filter and does not reorder the input", () => {
  const a = {
    name: "Test 10",
    repository_url: "",
    description: "",
    session_count: 2,
  };
  const b = { ...a, name: "Test 2", session_count: 0 };
  const projects = [a, b];
  assert.deepEqual(visibleProjects(projects, "TEST", "empty", "recent"), [b]);
  assert.deepEqual(visibleProjects(projects, "", "all", "name"), [b, a]);
  assert.deepEqual(projects, [a, b]);
});

test("sandbox sort, first sample and search across stopped sessions", () => {
  const a = {
    name: "task",
    running: true,
    warm: true,
    cpu_percent: 20,
    mem_used_bytes: 90,
  };
  const b = { ...a, name: "build", cpu_percent: 40, mem_used_bytes: 50 };
  const c = { ...a, name: "test", project_name: "Docs", running: false };
  const d = { ...b, warm: false };
  const data = [c, a, b, d];
  assert.deepEqual(visibleSandboxes(data, "", "cpu", false), [b, a, d]);
  assert.deepEqual(visibleSandboxes(data, "", "mem", true), [a, b, d, c]);
  assert.deepEqual(visibleSandboxes(data, " DOCS ", "cpu", false), [c]);
  assert.deepEqual(visibleSandboxes(data, "nothing", "mem", true), []);
  assert.deepEqual(data, [c, a, b, d]);
});

test("scrubbing uses elapsed time across uneven intervals", () => {
  assert.equal(nearestSample([], 0), null);
  assert.equal(nearestSample([1], 0.5), 0);
  assert.equal(nearestSample([0, 10, 15, 100], 0.7), 3);
  assert.equal(nearestSample([0, 10, 15, 100], 0.11), 1);
});

test("monitoring distinguishes stale, paused and unsampled data from live data", () => {
  const sample = { available: true, sampled: true, server: { ready: true } };
  assert.equal(
    monitoringStatus(undefined, true, true, false),
    "Connection failed",
  );
  assert.equal(monitoringStatus(sample, false, false, false), "Offline");
  assert.equal(monitoringStatus(sample, true, true, false), "Last known data");
  assert.equal(monitoringStatus(sample, true, false, true), "Paused");
  assert.equal(
    monitoringStatus({ ...sample, sampled: false }, true, false, false),
    "Waiting for samples",
  );
  assert.equal(
    monitoringStatus({ ...sample, available: false }, true, false, false),
    "Metrics disabled",
  );
  assert.equal(monitoringStatus(sample, true, false, false), "Live");
});
