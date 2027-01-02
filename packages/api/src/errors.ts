import type { ProblemDetails } from "./types.js";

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
 * Uniform structured error thrown by `@mobius/api` for RFC 9457 Problem Details,
 * network failures, and timeouts across both web and mobile clients.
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

function parseRetryAfterMs(
  header: string | null | undefined,
): number | undefined {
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

function friendlyMessage(status: number, code: string, title: string): string {
  switch (code) {
    case "invalid_credentials":
      return "Your session expired. Please sign in again.";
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

function buildHttpError(
  status: number,
  statusText: string,
  body: unknown,
  requestId: string | null,
  retryAfterHeader: string | null | undefined,
  cause?: unknown,
): ApiError {
  const problem = isProblemLike(body) ? body : undefined;
  const code =
    typeof problem?.code === "string" && problem.code
      ? problem.code
      : `http_${status}`;
  const title =
    typeof problem?.title === "string" && problem.title
      ? problem.title
      : statusText || `HTTP ${status}`;

  return new ApiError({
    message: friendlyMessage(status, code, title),
    status,
    code,
    title,
    fields: problem?.fields,
    requestId,
    retryAfterMs: parseRetryAfterMs(retryAfterHeader),
    cause,
  });
}

export function apiErrorFromResponse(
  response: Response,
  body?: unknown,
): ApiError {
  return buildHttpError(
    response.status,
    response.statusText,
    body,
    response.headers.get("X-Request-ID"),
    response.headers.get("Retry-After"),
  );
}

export function isAbortError(error: unknown): boolean {
  return (
    (error instanceof Error && error.name === "AbortError") ||
    (typeof DOMException !== "undefined" &&
      error instanceof DOMException &&
      error.name === "AbortError")
  );
}

export function normalizeApiError(error: unknown): ApiError {
  if (error instanceof ApiError) {
    return error;
  }

  return new ApiError({
    message: error instanceof Error ? error.message : "Unexpected error.",
    status: 0,
    code: "unknown_error",
    cause: error,
  });
}
