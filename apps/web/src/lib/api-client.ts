import axios, {
  AxiosHeaders,
  isAxiosError,
  type InternalAxiosRequestConfig,
} from "axios";
import { useAuthStore } from "@/features/auth/auth-store";
import type { TokenPair } from "@/features/auth/types";
import { env } from "@/lib/env";

const REFRESH_PATH = "/api/v1/auth/refresh";
const PUBLIC_AUTH_PATHS = new Set([
  "/api/v1/onboarding/status",
  "/api/v1/onboarding",
  "/api/v1/auth/signin",
  "/api/v1/auth/pair",
  REFRESH_PATH,
]);

type RetryableConfig = InternalAxiosRequestConfig & {
  _retried?: boolean;
};

let inflightRefresh: Promise<TokenPair | null> | null = null;
let onSessionRevoked: (() => void) | null = null;

export function registerSessionRevokedHandler(handler: () => void) {
  onSessionRevoked = handler;
}

/**
 * Serializes refresh token rotation across concurrent 401 responses.
 * Mobius revokes the entire session if a rotated refresh token is reused.
 */
async function refreshTokensOnce(
  failedAccessToken: string,
): Promise<TokenPair | null> {
  const { accessToken, refreshToken, setTokens, clearSession } =
    useAuthStore.getState();

  if (!refreshToken) {
    clearSession();
    onSessionRevoked?.();
    return null;
  }

  // Another in-flight request already rotated the token pair.
  if (accessToken && accessToken !== failedAccessToken) {
    return {
      access_token: accessToken,
      refresh_token: refreshToken,
      expires_in: 900,
    };
  }

  if (!inflightRefresh) {
    inflightRefresh = (async () => {
      try {
        const res = await axios.post<TokenPair>(
          REFRESH_PATH,
          { refresh_token: refreshToken },
          {
            baseURL: env.VITE_API_BASE_URL,
            withCredentials: true,
            headers: {
              Accept: "application/json",
              "Content-Type": "application/json",
            },
          },
        );
        if (!res.data.access_token || !res.data.refresh_token) {
          clearSession();
          onSessionRevoked?.();
          return null;
        }
        setTokens(res.data);
        return res.data;
      } catch (err) {
        if (
          isAxiosError(err) &&
          (err.response?.status === 401 || err.response?.status === 403)
        ) {
          clearSession();
          onSessionRevoked?.();
        }
        return null;
      } finally {
        inflightRefresh = null;
      }
    })();
  }

  return inflightRefresh;
}

export const apiClient = axios.create({
  baseURL: env.VITE_API_BASE_URL,
  withCredentials: true,
  headers: {
    Accept: "application/json",
  },
});

apiClient.interceptors.request.use((config) => {
  const { accessToken } = useAuthStore.getState();
  const headers = AxiosHeaders.from(config.headers);
  if (accessToken && !headers.has("Authorization")) {
    headers.set("Authorization", `Bearer ${accessToken}`);
  }
  config.headers = headers;
  return config;
});

apiClient.interceptors.response.use(
  (response) => response,
  async (error: unknown) => {
    if (!isAxiosError(error) || !error.config) {
      return Promise.reject(error);
    }

    const config = error.config as RetryableConfig;
    const status = error.response?.status;
    const requestUrl = config.url ?? "";

    if (
      status !== 401 ||
      config._retried ||
      PUBLIC_AUTH_PATHS.has(requestUrl)
    ) {
      return Promise.reject(error);
    }

    const authHeader = AxiosHeaders.from(config.headers).get("Authorization");
    const failedToken =
      typeof authHeader === "string" && authHeader.startsWith("Bearer ")
        ? authHeader.slice(7)
        : (useAuthStore.getState().accessToken ?? "");

    if (!failedToken) {
      return Promise.reject(error);
    }

    config._retried = true;
    const refreshed = await refreshTokensOnce(failedToken);
    if (!refreshed) {
      return Promise.reject(error);
    }

    const headers = AxiosHeaders.from(config.headers);
    headers.set("Authorization", `Bearer ${refreshed.access_token}`);
    config.headers = headers;
    return apiClient(config);
  },
);

export { isAxiosError };
