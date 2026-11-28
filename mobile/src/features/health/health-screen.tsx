import { useEffect, useState } from "react";
import {
  ActivityIndicator,
  AppState,
  Pressable,
  StyleSheet,
  Text,
  View,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { getSystemStatus, type SystemStatus } from "@/core/api/client";
import { createSystemStream, type StreamState } from "@/core/api/system-stream";
import { readApiConfig } from "@/core/config/env";

type Status =
  | { kind: "loading" }
  | { kind: "ready"; system: SystemStatus }
  | { kind: "error"; message: string };

export function HealthScreen() {
  const config = readApiConfig();
  const apiUrl = "url" in config ? config.url : undefined;
  const [attempt, setAttempt] = useState(0);
  const [status, setStatus] = useState<Status>({ kind: "loading" });

  const [streamState, setStreamState] = useState<StreamState>("paused");
  const [lastEvent, setLastEvent] = useState<string>();

  useEffect(() => {
    if (!apiUrl) return;

    const stream = createSystemStream(apiUrl, {
      state: setStreamState,
      event: (event) =>
        setLastEvent(event ? `${event.type} · ${event.timestamp}` : undefined),
      reset: () => setAttempt((previous) => previous + 1),
    });
    if (!AppState.currentState || AppState.currentState === "active")
      stream.resume();
    const subscription = AppState.addEventListener("change", (state) => {
      if (state === "active") {
        setAttempt((previous) => previous + 1);
        stream.resume();
      } else {
        stream.pause();
        setStreamState("paused");
      }
    });
    return () => {
      subscription.remove();
      stream.pause();
    };
  }, [apiUrl]);

  useEffect(() => {
    if (!apiUrl) return;

    const controller = new AbortController();
    getSystemStatus(apiUrl, controller.signal).then(
      (system) => {
        if (!controller.signal.aborted) setStatus({ kind: "ready", system });
      },
      (error: unknown) => {
        if (!controller.signal.aborted) {
          setStatus({
            kind: "error",
            message:
              error instanceof Error ? error.message : "Backend check failed.",
          });
        }
      },
    );

    return () => controller.abort();
  }, [apiUrl, attempt]);

  function retry() {
    setStatus({ kind: "loading" });
    setAttempt((previous) => previous + 1);
  }

  const title =
    "error" in config
      ? "API configuration needed"
      : {
          loading: "Checking backend…",
          ready:
            status.kind === "ready" && status.system.ready
              ? "Backend online"
              : "Backend not ready",
          error: "Backend unavailable",
        }[status.kind];
  const detail =
    "error" in config
      ? config.error
      : status.kind === "error"
        ? status.message
        : undefined;

  return (
    <SafeAreaView style={styles.screen}>
      <View style={styles.content}>
        <Text accessibilityRole="header" style={styles.title}>
          Mobius
        </Text>
        <View style={styles.card}>
          <View style={styles.row}>
            {apiUrl && status.kind === "loading" && (
              <ActivityIndicator color="#285849" />
            )}
            <Text accessibilityLiveRegion="polite" style={styles.status}>
              {title}
            </Text>
          </View>
          {detail && (
            <Text accessibilityLiveRegion="polite" style={styles.detail}>
              {detail}
            </Text>
          )}
          {status.kind === "ready" && (
            <Text style={styles.detail}>
              Version {status.system.version} · Uptime{" "}
              {status.system.uptime_seconds}s
            </Text>
          )}
          {apiUrl && (
            <Text accessibilityLiveRegion="polite" style={styles.detail}>
              Event stream: {streamState}
            </Text>
          )}
          {lastEvent && <Text style={styles.detail}>{lastEvent}</Text>}
          {apiUrl && status.kind === "error" && (
            <Pressable
              accessibilityRole="button"
              onPress={retry}
              style={styles.button}
            >
              <Text style={styles.buttonText}>Retry</Text>
            </Pressable>
          )}
        </View>
      </View>
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  screen: { flex: 1, justifyContent: "center", backgroundColor: "#f0f4f0" },
  content: {
    width: "100%",
    maxWidth: 480,
    alignSelf: "center",
    padding: 24,
    gap: 24,
  },
  title: { color: "#173b32", fontSize: 46, fontWeight: "700" },
  card: {
    backgroundColor: "#fff",
    borderColor: "#c8d9cf",
    borderWidth: 1,
    borderRadius: 20,
    padding: 20,
    gap: 14,
  },
  row: { flexDirection: "row", alignItems: "center", gap: 10 },
  status: { flexShrink: 1, color: "#173b32", fontSize: 20, fontWeight: "600" },
  detail: { color: "#355449", fontSize: 16 },
  button: {
    alignSelf: "flex-start",
    justifyContent: "center",
    minHeight: 48,
    backgroundColor: "#235344",
    borderRadius: 10,
    paddingHorizontal: 20,
  },
  buttonText: { color: "#fff", fontSize: 16, fontWeight: "600" },
});
