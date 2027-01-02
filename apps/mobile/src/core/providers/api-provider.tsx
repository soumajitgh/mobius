import {
  createMobiusApiClient,
  isApiError,
  type MobiusApiClient,
} from "@mobius/api";
import {
  focusManager,
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import * as Network from "expo-network";
import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { AppState, Platform, type AppStateStatus } from "react-native";

import { useAuth } from "@/core/auth/auth-context";
import { mobileClientHeaders } from "@/core/auth/pairing";

const ApiClientContext = createContext<MobiusApiClient | null>(null);

function createAppQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 4_000,
        gcTime: 5 * 60_000,
        refetchOnWindowFocus: true,
        refetchOnReconnect: true,
        retry(failureCount, error) {
          if (failureCount >= 2) return false;
          if (isApiError(error)) {
            return error.isRetryable;
          }
          return true;
        },
        retryDelay(attempt, error) {
          if (isApiError(error) && error.retryAfterMs !== undefined) {
            return Math.min(error.retryAfterMs, 30_000);
          }
          return Math.min(1_000 * 2 ** attempt, 15_000);
        },
      },
      mutations: {
        retry: false,
      },
    },
  });
}

export function ApiProvider({ children }: { children: ReactNode }) {
  const { session, updateSession, handleSessionRevoked } = useAuth();
  const [queryClient] = useState(createAppQueryClient);

  // Pause TanStack Query polling immediately when the app leaves foreground.
  useEffect(() => {
    if (Platform.OS === "web") return;
    const onAppStateChange = (state: AppStateStatus) => {
      focusManager.setFocused(state === "active");
    };
    const sub = AppState.addEventListener("change", onAppStateChange);
    return () => sub.remove();
  }, []);

  // Pause requests when offline and automatically resume on reconnect.
  useEffect(() => {
    let active = true;
    void Network.getNetworkStateAsync()
      .then((state) => {
        if (!active) return;
        const online =
          state.isConnected !== false && state.isInternetReachable !== false;
        onlineManager.setOnline(online);
      })
      .catch(() => {
        // Default to online if network state cannot be queried.
      });

    const sub = Network.addNetworkStateListener((state) => {
      const online =
        state.isConnected !== false && state.isInternetReachable !== false;
      onlineManager.setOnline(online);
    });
    return () => {
      active = false;
      sub.remove();
    };
  }, []);

  const serverUrl = session?.serverUrl ?? "";
  const apiClient = useMemo(
    () =>
      createMobiusApiClient({
        baseUrl: serverUrl,
        clientHeaders: mobileClientHeaders(),
        initialTokens: session
          ? {
              accessToken: session.accessToken,
              refreshToken: session.refreshToken,
            }
          : null,
        onTokensRefreshed(pair) {
          if (!serverUrl) return;
          return updateSession({
            serverUrl,
            accessToken: pair.access_token,
            refreshToken: pair.refresh_token,
          });
        },
        onSessionRevoked: handleSessionRevoked,
      }),
    // Recreate client only when switching servers; token rotations update in place via setTokens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [serverUrl, updateSession, handleSessionRevoked],
  );

  // Keep the client's active token pair synchronized and clear caches on unpair.
  useEffect(() => {
    apiClient.setTokens(
      session
        ? {
            accessToken: session.accessToken,
            refreshToken: session.refreshToken,
          }
        : null,
    );
    if (!session) {
      apiClient.clearCache();
      queryClient.clear();
    }
  }, [session, apiClient, queryClient]);

  return (
    <QueryClientProvider client={queryClient}>
      <ApiClientContext.Provider value={apiClient}>
        {children}
      </ApiClientContext.Provider>
    </QueryClientProvider>
  );
}

export function useApiClient(): MobiusApiClient {
  const client = useContext(ApiClientContext);
  if (!client) {
    throw new Error("useApiClient must be used inside ApiProvider");
  }
  return client;
}
