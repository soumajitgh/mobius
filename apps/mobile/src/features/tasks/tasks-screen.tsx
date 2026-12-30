import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useFocusEffect, useRouter } from "expo-router";
import {
  CheckCircle2,
  ChevronDown,
  CircleAlert,
  CircleDashed,
  CirclePause,
  CircleX,
  Ellipsis,
  Loader,
  Plus,
  ShieldQuestion,
  Zap,
} from "lucide-react-native";
import { useCallback, useState } from "react";
import {
  ActivityIndicator,
  Alert,
  Pressable,
  RefreshControl,
  ScrollView,
  SectionList,
  View,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import { BottomSheet } from "@/shared/components/bottom-sheet";
import {
  DayHeading,
  ListNotice,
  PageGradient,
  useOnline,
} from "@/shared/components/list-layout";
import { OptionSheet } from "@/shared/components/option-sheet";
import { PageTitle } from "@/shared/components/page-title";
import { Text } from "@/shared/ui/text";
import { useApiClient } from "@/core/providers/api-provider";
import { apiErrorFromResponse, isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors as colors } from "@/core/theme/tokens";
import { relativeTime } from "@/features/projects";
import {
  modes,
  taskColumn,
  taskGroups,
  type Column,
  type Task,
  type TaskMode,
} from "./model";
import { TaskComposer, type TaskTarget } from "./task-composer";

const states = {
  queued: {
    label: "Queued",
    icon: CircleDashed,
    color: colors.mutedForeground,
  },
  running: { label: "Running", icon: Loader, color: colors.statusBuilding },
  approval: {
    label: "Needs approval",
    icon: ShieldQuestion,
    color: colors.statusQueued,
  },
  failed: { label: "Failed", icon: CircleAlert, color: colors.destructive },
  done: { label: "Done", icon: CheckCircle2, color: colors.statusReady },
  cancelled: {
    label: "Cancelled",
    icon: CircleX,
    color: colors.mutedForeground,
  },
};
const tabs = [
  { id: "queue", label: "Queue" },
  { id: "running", label: "Running" },
  { id: "history", label: "History" },
] as const;
const options = [
  { id: "auto", label: "Auto · Based on host capacity" },
  { id: "one", label: "One task at a time" },
  { id: "two", label: "Up to 2 at a time" },
  { id: "four", label: "Up to 4 at a time" },
  { id: "paused", label: "Pause new tasks" },
] as const;

function TaskRow({
  item,
  index,
  show,
  open,
}: {
  item: Task;
  index: number;
  show: () => void;
  open: () => void;
}) {
  const { label, color, icon: Icon } = states[item.status];
  const queued = item.status === "queued";
  return (
    <View className="mx-4 mt-2 flex-row items-start rounded-2xl border border-border bg-card">
      <Pressable
        accessibilityRole="button"
        accessibilityHint={queued ? "View task details" : "Open session"}
        onPress={queued ? show : open}
        className="flex-1 gap-2 py-4 pl-4 active:opacity-60"
      >
        <View className="flex-row items-center gap-2">
          <Icon size={16} color={color} strokeWidth={2} />
          <Text style={{ color }} className="font-sans-medium text-xs">
            {queued ? `Queue · ${index + 1}` : label}
          </Text>
          <Text className="ml-auto text-xs text-muted-foreground">
            {relativeTime(item.updated_at)}
          </Text>
        </View>
        <Text
          className="font-sans-medium text-[16px] leading-[22px]"
          numberOfLines={3}
        >
          {item.prompt}
        </Text>
        <Text numberOfLines={1} className="text-[13px] text-muted-foreground">
          {item.project_name} · {item.session_title || "New session"}
        </Text>
        {item.detail && item.status !== "queued" ? (
          <Text numberOfLines={2} className="text-[13px] text-destructive">
            {item.detail}
          </Text>
        ) : null}
        {item.status === "approval" && (
          <Text className="font-sans-medium text-sm text-primary">
            Review request →
          </Text>
        )}
      </Pressable>
      <Pressable
        accessibilityRole="button"
        accessibilityLabel="Task details and actions"
        onPress={show}
        className="h-12 w-12 items-center justify-center active:opacity-60"
      >
        <Ellipsis size={18} color={colors.mutedForeground} />
      </Pressable>
    </View>
  );
}

export function TasksScreen() {
  const router = useRouter();
  const api = useApiClient();
  const cache = useQueryClient();
  const { isDataSaverActive, settings } = useSettings();
  const online = useOnline();
  const [focused, setFocused] = useState(true);
  const [filter, setFilter] = useState<Column | null>(null);
  const [modeOpen, setModeOpen] = useState(false);
  const [selected, setSelected] = useState("");
  const [composer, setComposer] = useState<{
    initial?: TaskTarget;
    initialText?: string;
  } | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const board = useQuery({
    queryKey: ["tasks"],
    queryFn: async ({ signal }) => {
      const { data, response, error } = await api.raw.GET("/api/v1/tasks", {
        signal,
      });
      if (!data) throw apiErrorFromResponse(response, error);
      return data;
    },
    refetchInterval: !focused ? false : isDataSaverActive ? 60000 : 5000,
  });
  useFocusEffect(
    useCallback(() => {
      setFocused(true);
      void cache.invalidateQueries({ queryKey: ["tasks"] });
      return () => setFocused(false);
    }, [cache]),
  );
  const update = useMutation({
    retry: false,
    networkMode: "always",
    mutationFn: async (action: { mode: TaskMode } | { cancel: string }) => {
      const { response, error } =
        "mode" in action
          ? await api.raw.PATCH("/api/v1/account/preferences", {
              body: { task_mode: action.mode },
            })
          : await api.raw.POST("/api/v1/tasks/{taskId}/cancel", {
              params: { path: { taskId: action.cancel } },
            });
      if (!response.ok) throw apiErrorFromResponse(response, error);
    },
    onSuccess: async () => {
      setSelected("");
      await cache.invalidateQueries({ queryKey: ["tasks"] });
    },
    onError: () =>
      Alert.alert(
        "Couldn’t update the queue",
        "Refresh to check the latest status.",
      ),
  });
  const data = board.data;
  const offline = !online || board.isPaused;
  const groups = taskGroups(data?.tasks ?? []);
  const sections = [
    { id: "running", title: "In progress", data: groups.running },
    { id: "queue", title: "Up next", data: groups.queue },
    { id: "history", title: "Recent history", data: groups.history },
  ].filter((s) => s.data.length && (!filter || s.id === filter));
  const current = data?.tasks.find((t) => t.id === selected);
  const open = (t: Task) => {
    setSelected("");
    router.push({
      pathname: "/sessions/[sessionId]",
      params: { sessionId: t.session_id },
    });
  };
  const blocked = offline || update.isPending;
  const refresh = async () => {
    if (offline || refreshing) return;
    setRefreshing(true);
    try {
      await board.refetch();
    } finally {
      setRefreshing(false);
    }
  };
  const paused = data?.mode === "paused";
  const Status = paused ? CirclePause : Zap;
  const hold =
    data?.hold ||
    (groups.queue.length &&
    groups.queue.every((t) => t.detail === "Session busy")
      ? "Waiting for sessions"
      : "");
  const error =
    offline || board.isError ? (
      <ListNotice
        inline={!!data}
        title={
          offline
            ? data
              ? "Offline · Showing cached tasks"
              : "You’re offline"
            : isApiError(board.error) && board.error.status === 404
              ? "Update your server to use Tasks"
              : "Couldn’t refresh tasks"
        }
        action={!offline ? { label: "Retry", onPress: refresh } : undefined}
      />
    ) : null;
  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <PageGradient />
      <View className="min-h-[60px] flex-row items-center px-4">
        <PageTitle className="flex-1">Tasks</PageTitle>
        {data && (
          <Pressable
            accessibilityRole="button"
            accessibilityLabel={`Queue settings, ${modes[data.mode]}`}
            disabled={blocked}
            onPress={() => setModeOpen(true)}
            className="min-h-12 flex-row items-center gap-2 active:opacity-60"
          >
            <Status
              size={16}
              color={paused ? colors.statusQueued : colors.primary}
            />
            <Text className="font-sans-medium text-sm">{modes[data.mode]}</Text>
            <ChevronDown size={16} color={colors.mutedForeground} />
          </Pressable>
        )}
      </View>
      {data && (
        <View className="gap-3 border-b border-border px-4 pb-4">
          <View className="flex-row gap-2">
            {tabs.map((tab) => {
              const active = filter === tab.id;
              return (
                <Pressable
                  key={tab.id}
                  accessibilityRole="button"
                  accessibilityState={{ selected: active }}
                  accessibilityHint="Tap again to show the full board"
                  onPress={() => setFilter(active ? null : tab.id)}
                  className={`flex-1 gap-1 rounded-xl border px-3 py-2.5 active:opacity-70 ${active ? "border-primary bg-secondary" : "border-border bg-card"}`}
                >
                  <Text
                    className={`font-sans-semibold text-[22px] ${active ? "text-primary" : "text-foreground"}`}
                  >
                    {groups[tab.id].length}
                  </Text>
                  <Text className="text-[13px] text-muted-foreground">
                    {tab.label}
                  </Text>
                </Pressable>
              );
            })}
          </View>
          <View className="flex-row items-center gap-2">
            <View
              className="h-2 w-2 rounded-full"
              style={{
                backgroundColor:
                  offline || board.isError
                    ? colors.mutedForeground
                    : hold
                      ? colors.statusQueued
                      : colors.statusReady,
              }}
            />
            <Text className="flex-1 text-[13px] text-muted-foreground">
              {offline || board.isError
                ? "Last known status"
                : hold || "Queue ready"}
            </Text>
            {data.capacity > 0 && (
              <Text className="text-[13px] text-muted-foreground">
                {data.capacity} {data.capacity === 1 ? "slot" : "slots"} max
              </Text>
            )}
          </View>
        </View>
      )}
      <SectionList
        sections={sections}
        keyExtractor={(item) => item.id}
        stickySectionHeadersEnabled={false}
        contentContainerStyle={{ flexGrow: 1, paddingBottom: 100 }}
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
            onRefresh={refresh}
            tintColor={colors.primary}
            colors={[colors.primary]}
          />
        }
        ListHeaderComponent={data ? (error ?? undefined) : undefined}
        ListEmptyComponent={
          !data ? (
            (error ?? (
              <ActivityIndicator
                accessibilityLabel="Loading tasks"
                className="mt-10"
                color={colors.primary}
              />
            ))
          ) : (
            <ListNotice
              title={
                filter === "queue"
                  ? "Queue is empty"
                  : filter === "running"
                    ? "Nothing running"
                    : filter === "history"
                      ? "No finished tasks"
                      : "Plan your next task"
              }
              message={
                filter
                  ? undefined
                  : "Choose a session and queue a follow-up. The server keeps working when you close the app."
              }
              action={
                filter
                  ? { label: "Show all tasks", onPress: () => setFilter(null) }
                  : undefined
              }
            />
          )
        }
        renderSectionHeader={({ section }) => (
          <DayHeading title={section.title} />
        )}
        renderItem={({ item, index }) => (
          <TaskRow
            item={item}
            index={index}
            open={() => open(item)}
            show={() => setSelected(item.id)}
          />
        )}
      />
      {data && !offline && (
        <Pressable
          accessibilityRole="button"
          onPress={() => setComposer({})}
          className="absolute bottom-5 right-5 min-h-14 flex-row items-center gap-2 rounded-full bg-primary px-5 active:opacity-80"
          style={{ elevation: 5 }}
        >
          <Plus size={21} color={colors.primaryForeground} />
          <Text className="font-sans-semibold text-[15px] text-primary-foreground">
            New task
          </Text>
        </Pressable>
      )}
      {data && (
        <OptionSheet<TaskMode>
          isOpen={modeOpen}
          title="Parallel tasks · Limited by host load"
          options={options}
          value={data.mode}
          onClose={() => setModeOpen(false)}
          onChange={(mode) => update.mutate({ mode })}
          hapticsEnabled={settings.hapticsEnabled}
        />
      )}
      {composer && (
        <TaskComposer
          {...composer}
          close={() => setComposer(null)}
          queued={() => {
            setComposer(null);
            setFilter(null);
          }}
        />
      )}
      {current && (
        <BottomSheet close={() => setSelected("")}>
          <ScrollView>
            <Text
              className="pt-4 font-sans-medium text-sm"
              style={{ color: states[current.status].color }}
            >
              {states[current.status].label} · {current.harness}
            </Text>
            <Text className="py-3 text-base leading-6" selectable>
              {current.prompt}
            </Text>
            <Text className="text-sm text-muted-foreground">
              {current.project_name} · {current.session_title || "New session"}
            </Text>
            {current.detail ? (
              <Text className="pt-2 text-sm text-muted-foreground">
                {current.detail}
              </Text>
            ) : null}
            <Pressable
              accessibilityRole="button"
              onPress={() => open(current)}
              className="mt-5 min-h-12 items-center justify-center rounded-xl bg-secondary"
            >
              <Text className="font-sans-medium text-primary">
                Open session
              </Text>
            </Pressable>
            {!blocked &&
              (taskColumn(current.status) === "history" ? (
                <Pressable
                  accessibilityRole="button"
                  onPress={() => {
                    setSelected("");
                    setComposer({
                      initial: {
                        id: current.session_id,
                        title: current.session_title,
                        project_name: current.project_name,
                        harness: current.harness as TaskTarget["harness"],
                      },
                      initialText: current.prompt,
                    });
                  }}
                  className="min-h-12 items-center justify-center"
                >
                  <Text className="font-sans-medium">Queue again…</Text>
                </Pressable>
              ) : (
                <Pressable
                  accessibilityRole="button"
                  onPress={() =>
                    Alert.alert(
                      "Cancel this task?",
                      current.status === "queued"
                        ? "Remove it from the queue."
                        : "Stop the agent. Changes already made will remain.",
                      [
                        { text: "Keep task", style: "cancel" },
                        {
                          text: "Cancel task",
                          style: "destructive",
                          onPress: () => update.mutate({ cancel: current.id }),
                        },
                      ],
                    )
                  }
                  className="min-h-12 items-center justify-center"
                >
                  <Text className="font-sans-medium text-destructive">
                    Cancel task
                  </Text>
                </Pressable>
              ))}
          </ScrollView>
        </BottomSheet>
      )}
    </SafeAreaView>
  );
}
