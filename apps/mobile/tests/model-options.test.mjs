import assert from "node:assert/strict";
import test from "node:test";
import { modelSections } from "../src/features/models/model-options.ts";

const choices = [
  {
    id: "one",
    provider_id: "openrouter",
    connection_name: "Work",
    model: "meta/muse-ember-1.1:free",
    name: "Ember",
    harnesses: ["opencode"],
  },
  {
    id: "two",
    provider_id: "openai",
    model: "gpt-5-mini",
    name: "Fast",
    harnesses: ["opencode", "codex"],
  },
  {
    id: "three",
    provider_id: "openrouter",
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
    ["Starred", "OpenAI API", "OpenRouter API"],
  );
  assert.deepEqual(
    modelSections(choices, "", "codex").flatMap((s) => s.data),
    [choices[1]],
  );
});
test("subscriptions come before API keys and never share a section", () => {
  const model = (id, provider_id) => ({
    id,
    provider_id,
    model: "claude-opus-5-5",
    name: "claude-opus-5-5",
    harnesses: ["claude"],
  });
  assert.deepEqual(
    modelSections(
      [model("key", "anthropic"), model("plan", "claude-subscription")],
      "",
      "claude",
    ).map((s) => [s.title, s.data.map((p) => p.id)]),
    [
      ["Claude subscription", ["plan"]],
      ["Anthropic API", ["key"]],
    ],
  );
  assert.deepEqual(
    modelSections(
      [model("key", "gemini"), model("plan", "antigravity-subscription")],
      "",
    ).map((s) => s.title),
    ["Antigravity subscription", "Google Gemini API"],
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
