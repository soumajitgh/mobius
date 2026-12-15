import assert from "node:assert/strict";
import test from "node:test";
import { modelSections } from "../src/features/sessions/model-options.ts";

const choices = [
  {
    id: "one",
    provider: "openrouter",
    connection_name: "Work",
    model: "meta/muse-ember-1.1:free",
    name: "Ember",
    harnesses: ["opencode"],
  },
  {
    id: "two",
    provider: "openai",
    model: "gpt-5-mini",
    name: "Fast",
    harnesses: ["opencode", "codex"],
  },
  {
    id: "three",
    provider: "openrouter",
    connection_name: "Home",
    model: "meta/muse-ember-1.1:free",
    name: "Ember",
    starred: true,
    harnesses: ["opencode"],
  },
];

test("starred models appear first, once, and respect harness compatibility", () => {
  assert.deepEqual(
    modelSections(choices, "", "opencode").map((s) => s.title),
    ["Starred", "OpenAI Platform", "OpenRouter"],
  );
  assert.deepEqual(
    modelSections(choices, "", "codex").flatMap((s) => s.data),
    [choices[1]],
  );
});
test("model search combines provider, account, preset and model terms", () => {
  assert.deepEqual(
    modelSections(choices, " OPENROUTER  work FREE ").flatMap((s) => s.data),
    [choices[0]],
  );
  assert.deepEqual(
    modelSections(choices, "fast").flatMap((s) => s.data),
    [choices[1]],
  );
  assert.deepEqual(modelSections(choices, "unknown"), []);
});
