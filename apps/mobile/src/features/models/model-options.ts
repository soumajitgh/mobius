import type { components } from "@/core/api/generated";
type LLMProfile = components["schemas"]["LLMProfile"];
type Session = components["schemas"]["Session"];

/** Provider names as the web dashboard shows them. */
const providerNames: Record<string, string> = {
  ollama: "Ollama",
  "openai-compatible": "OpenAI compatible",
  chatgpt: "ChatGPT subscription",
  "claude-subscription": "Claude subscription",
  "antigravity-subscription": "Antigravity subscription",
  openai: "OpenAI API",
  anthropic: "Anthropic API",
  gemini: "Google Gemini API",
  openrouter: "OpenRouter API",
};

export function providerName(provider: string) {
  return providerNames[provider] ?? provider;
}

/** Whether a provider bills a plan instead of an API key. */
export function isSubscription(provider: string) {
  return provider === "chatgpt" || provider.endsWith("-subscription");
}

/** Starred models first, then subscriptions, then API keys. */
export function modelSections(
  profiles: readonly LLMProfile[],
  query: string,
  harness?: Session["harness"],
) {
  const groups = new Map<
    string,
    { key: string; title: string; data: LLMProfile[] }
  >();
  const terms = query.trim().toLowerCase().split(/\s+/);
  for (const p of profiles) {
    if (harness && !p.harnesses.includes(harness)) continue;
    const title = providerName(p.provider);
    const text = [
      title,
      p.provider,
      p.connection_name,
      p.connection_id,
      p.model,
      p.name,
      p.thinking,
    ]
      .join(" ")
      .toLowerCase();
    if (!terms.every((term) => text.includes(term))) continue;
    const key = p.starred ? "starred" : p.provider;
    const group = groups.get(key) ?? {
      key,
      title: p.starred ? "Starred" : title,
      data: [] as LLMProfile[],
    };
    group.data.push(p);
    groups.set(key, group);
  }
  const sections = Array.from(groups.values()).sort(
    (a, b) =>
      Number(b.key === "starred") - Number(a.key === "starred") ||
      Number(isSubscription(b.key)) - Number(isSubscription(a.key)) ||
      a.title.localeCompare(b.title),
  );
  for (const section of sections)
    section.data.sort(
      (a, b) => a.model.localeCompare(b.model) || a.name.localeCompare(b.name),
    );
  return sections;
}
