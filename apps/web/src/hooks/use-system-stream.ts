import { useEffect, useState } from "react";
import { createSystemStream, type SystemStreamState } from "@mobius/api";
import { useQueryClient } from "@tanstack/react-query";
import { env } from "@/lib/env";

/**
 * Maintains the server's `/api/v1/system/stream` WebSocket while mounted.
 * When the server restarts or the event stream resets, all TanStack Query
 * caches are invalidated so the dashboard reflects fresh server state.
 */
export function useSystemStream(enabled: boolean): SystemStreamState {
  const queryClient = useQueryClient();
  const [state, setState] = useState<SystemStreamState>(
    enabled ? "connecting" : "paused",
  );

  useEffect(() => {
    if (!enabled) {
      return;
    }

    const baseUrl =
      env.MOBIUS_WEB_API_BASE_URL ||
      (typeof window !== "undefined" ? window.location.origin : "");
    if (!baseUrl) {
      return;
    }

    const stream = createSystemStream(baseUrl, {
      state: setState,
      event(event) {
        if (event?.type === "system.started") {
          void queryClient.invalidateQueries();
        }
      },
      reset() {
        void queryClient.invalidateQueries();
      },
    });

    stream.resume();

    function handleVisibility() {
      if (document.visibilityState === "visible") {
        stream.resume();
      } else {
        stream.pause();
      }
    }

    document.addEventListener("visibilitychange", handleVisibility);
    return () => {
      document.removeEventListener("visibilitychange", handleVisibility);
      stream.pause();
    };
  }, [enabled, queryClient]);

  return enabled ? state : "paused";
}
