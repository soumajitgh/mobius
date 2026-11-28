import { useEffect, useState } from "react";
import {
  ActivityIndicator,
  Pressable,
  StyleSheet,
  Text,
  View,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { getHealth } from "@/core/api/client";
import { readApiConfig } from "@/core/config/env";

type Status =
  { kind: "loading" } | { kind: "ready" } | { kind: "error"; message: string };

export function HealthScreen() {
  const config = readApiConfig();
  const apiUrl = "url" in config ? config.url : undefined;
  const [attempt, setAttempt] = useState(0);
  const [status, setStatus] = useState<Status>({ kind: "loading" });

  useEffect(() => {
    if (!apiUrl) return;

    const controller = new AbortController();
    getHealth(apiUrl, controller.signal).then(
      () => {
        if (!controller.signal.aborted) setStatus({ kind: "ready" });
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
          ready: "Backend online",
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
