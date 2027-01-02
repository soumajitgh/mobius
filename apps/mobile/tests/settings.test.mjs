import assert from "node:assert/strict";
import test from "node:test";
import {
  nextCommandUsage,
  parseCommandUsageJSON,
  parseSettingsJSON,
  pruneCommandUsage,
} from "../src/core/settings/command-usage.ts";
import { matchSettings } from "../src/features/settings/search.ts";

test("settings search matches groups, synonyms and multiword queries", () => {
  assert.deepEqual(matchSettings("  Preferences ", "", "https://local"), {
    connection: false,
    dataSaver: true,
    haptics: true,
    git: false,
    llm: false,
    danger: false,
  });
  assert.equal(matchSettings("Vibration").haptics, true);
  assert.equal(matchSettings("battery   saver").dataSaver, true);
  assert.equal(matchSettings("saver vibration").dataSaver, false);
});

test("connection matches local details only when paired", () => {
  assert.equal(matchSettings("server").connection, false);
  assert.equal(
    matchSettings("example", "me@Example.org", "https://local").connection,
    true,
  );
  assert.equal(
    matchSettings("local", undefined, "https://LOCAL").connection,
    true,
  );
  assert.deepEqual(matchSettings("   ", "", "https://local"), {
    connection: true,
    dataSaver: true,
    haptics: true,
    git: true,
    llm: true,
    danger: true,
  });
  assert.equal(Object.values(matchSettings("zzzz")).some(Boolean), false);
});

test("danger zone holds unpair and appears only when paired", () => {
  assert.equal(matchSettings("unpair").danger, false);
  const paired = matchSettings("unpair", "", "https://local");
  assert.equal(paired.danger, true);
  assert.equal(paired.connection, false);
  assert.equal(matchSettings("log out", "", "https://local").danger, true);
});

test("git matches its settings and loaded providers only when paired", () => {
  assert.equal(matchSettings("github").git, false);
  assert.equal(matchSettings("github", "", "https://local").git, true);
  assert.equal(matchSettings("commit author", "", "https://local").git, true);
  assert.equal(matchSettings("octocat", "", "https://local").git, false);
  assert.equal(
    matchSettings("OctoCat", "", "https://local", {
      git: "GitHub github.com octocat",
    }).git,
    true,
  );
});

test("llm matches providers, profiles and harnesses only when paired", () => {
  assert.equal(matchSettings("harness").llm, false);
  assert.equal(matchSettings("harness", "", "https://local").llm, true);
  assert.equal(matchSettings("api key", "", "https://local").llm, true);
  assert.equal(matchSettings("gpt-4o", "", "https://local").llm, false);
  assert.equal(
    matchSettings("GPT-4o", "", "https://local", {
      llm: "conn-openai OpenAI Platform Fast gpt-4o",
    }).llm,
    true,
  );
});

test("settings and command usage JSON parsers ignore corrupt payloads", () => {
  assert.deepEqual(parseSettingsJSON(null), {});
  assert.deepEqual(parseSettingsJSON("not-json"), {});
  assert.deepEqual(parseSettingsJSON("[]"), {});
  assert.deepEqual(
    parseSettingsJSON(JSON.stringify({ data_saver_mode: "on", bad: 123 })),
    { data_saver_mode: "on" },
  );

  assert.deepEqual(parseCommandUsageJSON(null), []);
  assert.deepEqual(parseCommandUsageJSON("{"), []);
  assert.deepEqual(
    parseCommandUsageJSON(
      JSON.stringify([
        {
          harnessKind: "claude",
          projectId: "p1",
          commandName: "review",
          count: 2,
          frecency: 1.5,
          lastUsedAt: 1000,
        },
        { harnessKind: "claude", count: "bad" },
      ]),
    ),
    [
      {
        harnessKind: "claude",
        projectId: "p1",
        commandName: "review",
        count: 2,
        frecency: 1.5,
        lastUsedAt: 1000,
      },
    ],
  );
});

test("nextCommandUsage decays frecency and pruneCommandUsage bounds records", () => {
  const day = 24 * 60 * 60 * 1000;
  const first = nextCommandUsage(undefined, "claude", "p1", "review", 1000);
  assert.equal(first.count, 1);
  assert.equal(first.frecency, 1);

  const second = nextCommandUsage(
    first,
    "claude",
    "p1",
    "review",
    1000 + 7 * day,
  );
  assert.equal(second.count, 2);
  assert.ok(Math.abs(second.frecency - 1.5) < 1e-9);

  const pruned = pruneCommandUsage(
    [
      { ...first, commandName: "old", lastUsedAt: 10 },
      { ...first, commandName: "new", lastUsedAt: 30 },
      { ...first, commandName: "mid", lastUsedAt: 20 },
    ],
    2,
  );
  assert.deepEqual(
    pruned.map((r) => r.commandName),
    ["new", "mid"],
  );
});
