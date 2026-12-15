import assert from "node:assert/strict";
import test from "node:test";
import { matchSettings } from "../src/features/settings/search.ts";

test("settings search matches groups, synonyms and multiword queries", () => {
  assert.deepEqual(matchSettings("  Preferences ", "", "https://local"), {
    connection: false,
    dataSaver: true,
    haptics: true,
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
