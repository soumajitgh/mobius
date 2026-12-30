import {
  ApiError,
  createMobiusApiClient,
  isApiError,
  type AuthTokens,
} from "@mobius/api";
import { useAuthStore } from "@/features/auth/auth-store";
import { env } from "@/lib/env";

let onSessionRevoked: (() => void) | null = null;

export function registerSessionRevokedHandler(handler: () => void) {
  onSessionRevoked = handler;
}

export const api = createMobiusApiClient({
  baseUrl: env.VITE_API_BASE_URL,
  withCredentials: true,
  clientHeaders: {
    "X-Client-Platform": "web",
  },
  getTokens(): AuthTokens | null {
    const { accessToken, refreshToken } = useAuthStore.getState();
    if (!accessToken && !refreshToken) {
      return null;
    }
    return {
      accessToken: accessToken ?? "",
      refreshToken: refreshToken ?? "",
    };
  },
  onTokensRefreshed(tokens) {
    useAuthStore.getState().setTokens({
      access_token: tokens.accessToken,
      refresh_token: tokens.refreshToken,
      expires_in: 900,
    });
  },
  onSessionRevoked() {
    useAuthStore.getState().clearSession();
    onSessionRevoked?.();
  },
});

export { ApiError, isApiError };
