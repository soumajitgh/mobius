/** Values loaded from the server that search should also match. */
export type SettingsSearchText = { git?: string; llm?: string };

export function matchSettings(
  query: string,
  email?: string,
  server?: string,
  loaded: SettingsSearchText = {},
) {
  const terms = query.toLowerCase().trim().split(/\s+/);
  const matches = (keywords: string) =>
    terms.every((term) => keywords.includes(term));
  return {
    connection:
      Boolean(server) &&
      matches(
        `connection account email paired server device offline ${email ?? ""} ${server ?? ""}`.toLowerCase(),
      ),
    dataSaver: matches(
      "preferences data saver battery low power mode auto refresh rate chart points",
    ),
    haptics: matches(
      "preferences haptic feedback haptics vibrate vibration taps chart interactions",
    ),
    git:
      Boolean(server) &&
      matches(
        `git providers default provider github gitlab gitea bitbucket azure devops token commit author name email identity noreply ${loaded.git ?? ""}`.toLowerCase(),
      ),
    llm:
      Boolean(server) &&
      matches(
        `llm ai model models profile profiles default provider providers api key keys openai chatgpt anthropic gemini openrouter harness opencode codex claude code antigravity google thinking agent ${loaded.llm ?? ""}`.toLowerCase(),
      ),
    danger:
      Boolean(server) &&
      matches(
        "danger zone unpair device disconnect sign out log out logout remove phone",
      ),
  };
}
