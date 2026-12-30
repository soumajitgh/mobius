import { QueryClient } from "@tanstack/react-query";
import { isApiError, registerSessionRevokedHandler } from "@/lib/api-client";

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30_000,
      refetchOnWindowFocus: false,
      retry(failureCount, error) {
        if (isApiError(error) && error.status >= 400 && error.status < 500) {
          return false;
        }
        return failureCount < 2;
      },
    },
  },
});

registerSessionRevokedHandler(() => {
  queryClient.clear();
});
