export function matchSettings(query: string, email?: string, server?: string) {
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
    danger:
      Boolean(server) &&
      matches(
        "danger zone unpair device disconnect sign out log out logout remove phone",
      ),
  };
}
