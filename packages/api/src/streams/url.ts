/**
 * Converts an HTTP/HTTPS API origin (or empty string on same-origin web) into
 * its corresponding `ws://` or `wss://` origin.
 */
export function toWebSocketOrigin(baseUrl: string): string {
  const effective =
    baseUrl.trim() ||
    (typeof globalThis.location !== "undefined"
      ? globalThis.location.origin
      : "");

  const url = new URL(effective);
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error("Expected an HTTP or HTTPS API origin.");
  }
  const scheme = url.protocol === "https:" ? "wss://" : "ws://";
  return `${scheme}${url.host}`;
}
