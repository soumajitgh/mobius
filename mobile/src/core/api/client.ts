import type { paths } from "./generated";

const healthPath = "/healthz" satisfies keyof paths;
type Health =
  paths[typeof healthPath]["get"]["responses"][200]["content"]["application/json"];
const timeoutMs = 5000;

export async function getHealth(
  baseUrl: string,
  signal: AbortSignal,
): Promise<Health> {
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
    const response = await fetch(baseUrl + healthPath, {
      method: "GET",
      headers: { Accept: "application/json" },
      signal: request.signal,
    });
    if (!response.ok)
      throw new Error(`Backend returned HTTP ${response.status}.`);

    const body: unknown = await response.json();
    if (
      typeof body !== "object" ||
      body === null ||
      !("status" in body) ||
      body.status !== "ok"
    ) {
      throw new Error("The backend returned an unexpected health response.");
    }
    return { status: body.status };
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
