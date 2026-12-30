import { useRouter } from "expo-router";
import {
  ArrowRight,
  Files,
  ArrowUpRight,
  GitBranch,
} from "lucide-react-native";
import { useEffect, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, View } from "react-native";

import { BottomSheet } from "@/shared/components/bottom-sheet";
import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { sessionState, StatusDot } from "@/shared/components/status";
import { useProjectSessions } from "@/features/projects";
import type { SessionChanges } from "../conversation/transcript";

export function SessionSwitcher({
  current,
  close,
}: {
  current: string;
  close: () => void;
}) {
  const query = useProjectSessions("");
  const router = useRouter();
  return (
    <BottomSheet close={close}>
      <Text className="py-4 font-sans-semibold text-lg text-foreground">
        Recent sessions
      </Text>
      <FlatList
        data={query.sessions}
        keyExtractor={(item) => item.id}
        onEndReached={() => {
          if (query.hasNextPage && !query.isFetching)
            void query.fetchNextPage();
        }}
        ListEmptyComponent={
          query.isPending ? (
            <ActivityIndicator color={themeColors.primary} />
          ) : (
            <Text className="py-4 text-muted-foreground">
              No sessions available
            </Text>
          )
        }
        ListFooterComponent={
          query.isError ? (
            <Pressable onPress={() => void query.refetch()}>
              <Text className="py-3 text-primary">Retry</Text>
            </Pressable>
          ) : undefined
        }
        renderItem={({ item }) => {
          const state = sessionState(item);
          return (
            <Pressable
              accessibilityRole="button"
              accessibilityState={{ selected: current === item.id }}
              className="flex-row items-center gap-3 py-3 border-t border-border"
              onPress={() => {
                close();
                if (item.id !== current)
                  router.replace({
                    pathname: "/sessions/[sessionId]",
                    params: { sessionId: item.id },
                  });
              }}
            >
              <StatusDot
                color={state.color}
                filled={state.filled}
                pulse={state.pulse}
              />
              <View className="flex-1">
                <Text
                  numberOfLines={1}
                  className={
                    item.id === current ? "text-primary" : "text-foreground"
                  }
                >
                  {item.title || "Untitled session"}
                </Text>
                <Text
                  numberOfLines={1}
                  className="text-xs text-muted-foreground"
                >
                  {item.project_name} · {state.label}
                </Text>
              </View>
            </Pressable>
          );
        }}
      />
    </BottomSheet>
  );
}

export function TurnTimer({ start }: { start: string }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  const elapsed = Math.floor((now - Date.parse(start)) / 1000);
  if (!Number.isFinite(elapsed) || elapsed < 0) return null;
  return (
    <Text className="font-mono text-[11px] text-muted-foreground">
      {Math.floor(elapsed / 60)}:{String(elapsed % 60).padStart(2, "0")}
    </Text>
  );
}

export function ReviewLink({
  changes,
  onPress,
}: {
  changes: SessionChanges;
  onPress: () => void;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      onPress={onPress}
      className="flex-row items-center gap-2 px-2 mx-4 min-h-11 active:opacity-70"
    >
      <Files size={15} color={themeColors.foreground} />
      <Text className="text-sm text-foreground">
        {changes.file_count} {changes.file_count === 1 ? "file" : "files"}
      </Text>
      <Text className="font-mono text-xs text-status-ready">
        +{changes.additions}
      </Text>
      <Text className="font-mono text-xs text-destructive">
        −{changes.deletions}
      </Text>
      <Text className="flex-1 text-right text-sm text-primary">Review</Text>
      <ArrowRight size={15} color={themeColors.primary} />
    </Pressable>
  );
}

const starters = [
  {
    title: "Explore the codebase",
    prompt: "Walk me through the project structure and the main entry points.",
  },
  {
    title: "Plan a feature",
    prompt: "Help me plan the following feature before making changes: ",
  },
  {
    title: "Investigate a bug",
    prompt: "Help me diagnose this issue and find the root cause: ",
  },
];

export function SessionWelcome({
  branch,
  ready,
  onChoose,
}: {
  branch: string;
  ready: boolean;
  onChoose: (prompt: string) => void;
}) {
  return (
    <View className="flex-1 justify-center items-center px-4 py-4">
      <Text className="font-sans-semibold text-[23px] tracking-tight text-foreground">
        What should we build?
      </Text>
      {branch ? (
        <View className="flex-row items-center gap-1.5 mt-1.5">
          <GitBranch size={13} color={themeColors.mutedForeground} />
          <Text
            className="font-mono text-[12px] text-muted-foreground shrink"
            numberOfLines={1}
            ellipsizeMode="middle"
          >
            {branch}
          </Text>
        </View>
      ) : null}
      {ready && (
        <View className="mt-6 w-full max-w-[340px]">
          {starters.map(({ title, prompt }, index) => (
            <Pressable
              key={title}
              accessibilityRole="button"
              accessibilityHint="Fill in the message field"
              onPress={() => onChoose(prompt)}
              className={`min-h-14 flex-row items-center gap-3 px-2 active:opacity-60 ${index ? "border-t border-border" : ""}`}
            >
              <Text className="flex-1 font-sans-medium text-[14px] text-foreground">
                {title}
              </Text>
              <ArrowUpRight size={16} color={themeColors.mutedForeground} />
            </Pressable>
          ))}
        </View>
      )}
    </View>
  );
}
