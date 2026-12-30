import type { components } from "./generated";

export type ProblemDetails = components["schemas"]["Problem"];

export type ApiErrorOptions = {
  message: string;
  status: number;
  code: string;
  title?: string;
  fields?: Record<string, string>;
  requestId?: string | null;
  retryAfterMs?: number;
  isNetworkError?: boolean;
  isTimeout?: boolean;
  cause?: unknown;
};

/**
 * Uniform structured error thrown by the Mobius mobile API client for HTTP
 * Problem Details (RFC 9457), network failures, and timeouts.
 */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly title: string;
  readonly fields?: Record<string, string>;
  readonly requestId: string | null;
  readonly retryAfterMs?: number;
  readonly isNetworkError: boolean;
  readonly isTimeout: boolean;

  constructor(options: ApiErrorOptions) {
    super(options.message);
    this.name = "ApiError";
    this.status = options.status;
    this.code = options.code;
    this.title = options.title ?? options.message;
    this.fields = options.fields;
    this.requestId = options.requestId ?? null;
    this.retryAfterMs = options.retryAfterMs;
    this.isNetworkError = options.isNetworkError ?? false;
    this.isTimeout = options.isTimeout ?? false;
    if (options.cause !== undefined) {
      this.cause = options.cause;
    }
  }

  get isAuthError(): boolean {
    return this.status === 401 || this.status === 403;
  }

  get isRateLimited(): boolean {
    return this.status === 429 || this.code === "rate_limited";
  }

  get isRetryable(): boolean {
    if (this.isNetworkError || this.isTimeout || this.isRateLimited) {
      return true;
    }
    return this.status >= 500;
  }
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError;
}

function parseRetryAfterMs(header: string | null): number | undefined {
  if (!header) return undefined;
  const seconds = Number(header.trim());
  if (Number.isFinite(seconds) && seconds >= 0) {
    return Math.round(seconds * 1000);
  }
  const targetMs = Date.parse(header);
  if (Number.isFinite(targetMs)) {
    return Math.max(0, targetMs - Date.now());
  }
  return undefined;
}

function isProblemLike(value: unknown): value is Partial<ProblemDetails> {
  return (
    typeof value === "object" &&
    value !== null &&
    ("code" in value || "title" in value || "status" in value)
  );
}

/**
 * Builds an ApiError from a non-2xx HTTP Response and optional parsed body.
 */
export function apiErrorFromResponse(
  response: Response,
  body?: unknown,
): ApiError {
  const requestId = response.headers.get("X-Request-ID");
  const retryAfterMs = parseRetryAfterMs(response.headers.get("Retry-After"));
  const problem = isProblemLike(body) ? body : undefined;
  const code =
    typeof problem?.code === "string" && problem.code
      ? problem.code
      : `http_${response.status}`;
  const title =
    typeof problem?.title === "string" && problem.title
      ? problem.title
      : response.statusText || `HTTP ${response.status}`;

  return new ApiError({
    message: friendlyMessage(response.status, code, title),
    status: response.status,
    code,
    title,
    fields: problem?.fields,
    requestId,
    retryAfterMs,
  });
}

function friendlyMessage(status: number, code: string, title: string): string {
  switch (code) {
    case "invalid_credentials":
      return "Your session expired. Please reconnect to your server.";
    case "rate_limited":
      return "Too many requests. Slowing down briefly.";
    case "metrics_unavailable":
      return "Resource monitoring is not enabled on this server.";
    case "onboarding_required":
      return "This mobius server has not completed initial setup yet.";
    case "not_ready":
      return "The server is still starting up.";
    case "git_provider_not_connected":
      return "Connect this Git provider before making it the default.";
    default:
      if (status >= 500) {
        return "The mobius server encountered an unexpected error.";
      }
      return title || `Request failed (HTTP ${status}).`;
  }
}
