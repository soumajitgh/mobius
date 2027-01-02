import { ApiError, apiErrorFromResponse } from "./errors.js";

/**
 * Wraps `fetch` with a manual `AbortController` deadline so it works uniformly
 * across browsers, React Native (Hermes), and Node.js without `AbortSignal.timeout`.
 * Caller-initiated aborts are rethrown as-is so TanStack Query treats them as
 * cancellations instead of retryable network errors.
 */
export async function fetchWithDeadline(
  input: Request,
  timeoutMs: number,
  fetchImpl: typeof fetch = fetch,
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
    return await fetchImpl(input, { signal: controller.signal });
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

export type EnvelopeResult<T> = {
  data?: { data: T };
  error?: unknown;
  response: Response;
};

/**
 * Unwraps an `openapi-fetch` response whose payload uses the Mobius `{ data: T }`
 * envelope, throwing a structured `ApiError` on failure.
 */
export function unwrapData<T>(result: EnvelopeResult<T>): T {
  if (result.error !== undefined || !result.response.ok || !result.data) {
    throw apiErrorFromResponse(result.response, result.error);
  }
  return result.data.data;
}

/**
 * Asserts that an `openapi-fetch` response with no body (e.g. `204 No Content`)
 * succeeded, throwing a structured `ApiError` otherwise.
 */
export function assertOk(result: {
  error?: unknown;
  response: Response;
}): void {
  if (result.error !== undefined || !result.response.ok) {
    throw apiErrorFromResponse(result.response, result.error);
  }
}

/**
 * Extracts the URL pathname without origin, query string, or hash.
 */
export function extractPathname(rawUrl: string): string {
  const withoutOrigin = rawUrl.replace(/^https?:\/\/[^/?#]+/i, "");
  const queryIndex = withoutOrigin.search(/[?#]/);
  return queryIndex >= 0 ? withoutOrigin.slice(0, queryIndex) : withoutOrigin;
}
