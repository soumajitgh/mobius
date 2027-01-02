const HTTP_ORIGIN_RE = /^(https?):\/\/([^/?#]+)(?:[/?#].*)?$/i;

/**
 * Converts an HTTP/HTTPS API origin (or empty string on same-origin web) into
 * its corresponding `ws://` or `wss://` origin without requiring a global `URL`
 * polyfill in React Native runtimes.
 */
export function toWebSocketOrigin(baseUrl: string): string {
  const effective =
    baseUrl.trim() ||
    (typeof globalThis.location !== "undefined"
      ? globalThis.location.origin
      : "");

  const match = HTTP_ORIGIN_RE.exec(effective);
  if (!match) {
    throw new Error("Expected an HTTP or HTTPS API origin.");
  }
  const scheme = match[1]?.toLowerCase() === "https" ? "wss://" : "ws://";
  return `${scheme}${match[2]}`;
}
