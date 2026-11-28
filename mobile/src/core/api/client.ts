import type { paths } from "./generated";

const statusPath = "/api/v1/system/status" satisfies keyof paths;
const eventsPath = "/api/v1/system/events" satisfies keyof paths;
export type SystemStatus =
  paths[typeof statusPath]["get"]["responses"][200]["content"]["application/json"];
const timeoutMs = 5000;

async function requestJSON(
  url: string,
  signal: AbortSignal,
): Promise<{ status: number; ok: boolean; body: string }> {
  const request = new AbortController();
  const cancel = () => request.abort();
  signal.addEventListener("abort", cancel);
  if (signal.aborted) cancel();

  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    request.abort();
  }, timeoutMs);

  try {
    const response = await fetch(url, {
      method: "GET",
      headers: { Accept: "application/json" },
      signal: request.signal,
    });
    // Read the body under the same deadline as the request headers.
    return {
      status: response.status,
      ok: response.ok,
      body: await response.text(),
    };
  } catch (error) {
    if (timedOut)
      throw new Error("The backend did not respond within 5 seconds.");
    if (error instanceof TypeError) {
      throw new Error(
        "Could not reach the backend. Check the API URL and network.",
      );
    }
    throw error;
  } finally {
    clearTimeout(timer);
    signal.removeEventListener("abort", cancel);
  }
}

export async function getSystemStatus(
  baseUrl: string,
  signal: AbortSignal,
): Promise<SystemStatus> {
  const response = await requestJSON(baseUrl + statusPath, signal);
  if (!response.ok)
    throw new Error(`Backend returned HTTP ${response.status}.`);
  const body: SystemStatus = JSON.parse(response.body);
  if (
    !body ||
    typeof body.ready !== "boolean" ||
    body.status !== (body.ready ? "ok" : "unavailable") ||
    typeof body.version !== "string" ||
    !body.version ||
    typeof body.started_at !== "string" ||
    !Number.isFinite(Date.parse(body.started_at)) ||
    !Number.isSafeInteger(body.uptime_seconds) ||
    body.uptime_seconds < 0
  ) {
    throw new Error("The backend returned an unexpected status response.");
  }
  return body;
}

export async function cursorNeedsReset(
  baseUrl: string,
  cursor: { streamID: string; sequence: number },
  signal: AbortSignal,
): Promise<boolean> {
  const query = `?stream_id=${cursor.streamID}&after=${cursor.sequence}&limit=1`;
  const response = await requestJSON(baseUrl + eventsPath + query, signal);
  if (response.status === 409) return true;
  if (!response.ok)
    throw new Error(`Event replay returned HTTP ${response.status}.`);
  return false;
}
