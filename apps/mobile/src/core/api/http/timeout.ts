import { ApiError } from "../errors";
export async function fetchWithDeadline(
  input: Request,
  timeoutMs: number,
): Promise<Response> {
  const controller = new AbortController();
  const upstream = input.signal;
  const onAbort = () => controller.abort();
  upstream?.addEventListener("abort", onAbort);
  if (upstream?.aborted) controller.abort();

  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeoutMs);

  try {
    return await fetch(input, { signal: controller.signal });
  } catch (error) {
    if (timedOut) {
      throw new ApiError({
        message: "The server did not respond in time.",
        status: 0,
        code: "timeout",
        isTimeout: true,
        cause: error,
      });
    }
    if (upstream?.aborted) {
      throw error;
    }
    throw new ApiError({
      message: "Could not reach the mobius server. Check your network.",
      status: 0,
      code: "network_error",
      isNetworkError: true,
      cause: error,
    });
  } finally {
    clearTimeout(timer);
    upstream?.removeEventListener("abort", onAbort);
  }
}
