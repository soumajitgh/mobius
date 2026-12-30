import { SessionRow, TopBar } from "../components/session-row";
import * as Haptics from "expo-haptics";
import { useRouter, useFocusEffect } from "expo-router";
import {
  X,
  ListChecks,
  Trash2,
  StarOff,
  FolderX,
  Folder,
  Star,
} from "lucide-react-native";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Alert,
  Pressable,
  BackHandler,
  Keyboard,
  ActivityIndicator,
  RefreshControl,
  SectionList,
  View,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { BottomSheet } from "@/shared/components/bottom-sheet";
import {
  ListNotice,
  DayHeading,
  PageGradient,
  useLocalDay,
  useOnline,
} from "@/shared/components/list-layout";
import {
  groupSessions,
  sessionTime,
  sessionListState,
} from "../lib/session-list";
import { IconButton } from "@/shared/components/icon-button";
import { OptionSheet, type Option } from "@/shared/components/option-sheet";
import { ListToolbar } from "@/shared/components/list-toolbar";
import { SwipeRow } from "../components/swipe-row";
import { NewSession, useOpenSession } from "../components/session-navigation";
import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { VStack } from "@/shared/ui/vstack";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

import {
  EmptyState,
  PageFooter,
  SessionSkeleton,
} from "@/shared/components/list-parts";
import {
  useChangeSessions,
  type SessionAction,
  useProject,
  useProjectSessions,
  useStarProject,
  type ProjectSession,
  type SessionFilter,
  type SessionSort,
} from "../hooks/use-projects";

const SEARCH_DEBOUNCE_MS = 250;

type TimelineFilter = "all" | SessionFilter;
const FILTERS = [
  { id: "all", label: "All" },
  { id: "active", label: "Active" },
  {
    id: "pull_request",
    label: "PRs",
    accessibilityLabel: "Open and draft pull requests",
  },
  { id: "stopped", label: "Stopped" },
] as const;

const SORT_OPTIONS: readonly Option<SessionSort>[] = [
  { id: "recent", label: "Recent activity" },
  { id: "newest", label: "Newest first" },
  { id: "oldest", label: "Oldest first" },
];

function errorMessage(error: unknown, fallback: string): string {
  return isApiError(error) ? error.message : fallback;
}

function useDebounced<T>(value: T, delayMs: number): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), delayMs);
    return () => clearTimeout(timer);
  }, [value, delayMs]);
  return debounced;
}

export function ProjectScreen({
  projectId = "",
  initialFilter = "all",
}: {
  projectId?: string;
  initialFilter?: "all" | "active";
}) {
  const router = useRouter();
  const online = useOnline();
  const day = useLocalDay();
  const { settings } = useSettings();
  const haptics = settings.hapticsEnabled;

  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<TimelineFilter>(initialFilter);
  const [sort, setSort] = useState<SessionSort>("recent");
  const openSession = useOpenSession();
  const query = useDebounced(search.trim(), SEARCH_DEBOUNCE_MS);
  const searching = query.length > 0;

  const projectQuery = useProject(projectId);
  const sessionsQuery = useProjectSessions(projectId, {
    query,
    sort,
    filter: filter === "all" ? undefined : filter,
  });
  const offline = !online || sessionsQuery.isPaused;
  const star = useStarProject(projectId);
  const { sessions, fetchNextPage, hasNextPage, isFetchingNextPage } =
    sessionsQuery;
  const [refreshing, setRefreshing] = useState(false);

  const project = projectQuery.data;
  const notFound =
    isApiError(projectQuery.error) && projectQuery.error.status === 404;

  const onRefresh = useCallback(async () => {
    if (offline || refreshing) return;
    setRefreshing(true);
    try {
      await Promise.all([
        projectId ? projectQuery.refetch() : undefined,
        sessionsQuery.refetch(),
      ]);
    } finally {
      setRefreshing(false);
    }
  }, [projectId, projectQuery, sessionsQuery, offline, refreshing]);

  const goBack = useCallback(() => {
    if (router.canGoBack()) router.back();
    else router.replace("/projects");
  }, [router]);

  const toggleStar = useCallback(() => {
    if (!project) return;
    if (haptics) {
      void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(
        () => undefined,
      );
    }
    star.mutate(!project.starred);
  }, [haptics, project, star]);

  const searchBusy = search.trim() !== query || sessionsQuery.isPlaceholderData;
  const listState = sessionListState({
    offline,
    count: sessions.length,
    pending: sessionsQuery.isPending,
    error: sessionsQuery.isError,
    placeholder: searchBusy,
    searching,
    filtered: filter !== "all",
  });
  const sections = useMemo(
    () => (listState === "rows" ? groupSessions(sessions, sort, day) : []),
    [sessions, sort, day, listState],
  );
  const canPage =
    !!hasNextPage && !offline && !searchBusy && !sessionsQuery.isFetching;
  const loadMore = () => {
    if (canPage && !sessionsQuery.isFetchNextPageError) void fetchNextPage();
  };
  const retry = { label: "Try again", onPress: () => void onRefresh() };
  const refreshFailed =
    (listState === "rows" && sessionsQuery.isRefetchError) ||
    (projectQuery.isError && listState !== "error");
  const projectUnavailable =
    projectQuery.isError && !project && !sessions.length && !offline;

  const change = useChangeSessions();
  const [selection, setSelection] = useState<Set<string>>(new Set());
  const [menu, setMenu] = useState<ProjectSession | null>(null);
  const selected = sessions.filter((s) => selection.has(s.id));
  const selecting = selected.length > 0;
  const pending = change.isPending;
  const clear = useCallback(() => setSelection(new Set()), []);
  const [deleting, setDeleting] = useState<ProjectSession[]>([]);
  useFocusEffect(
    useCallback(() => {
      if (!selecting) return;
      const sub = BackHandler.addEventListener("hardwareBackPress", () => {
        if (!pending) clear();
        return true;
      });
      return () => sub.remove();
    }, [selecting, pending, clear]),
  );
  function toggle(id: string) {
    Keyboard.dismiss();
    setSelection((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }
  function apply(
    action: SessionAction,
    targets: ProjectSession[],
    confirmed = false,
  ) {
    if (pending || !targets.length) return;
    if (offline) {
      Alert.alert("You’re offline", "Reconnect before updating sessions.");
      return;
    }
    if (action === "delete" && !confirmed) {
      setDeleting(targets);
      return;
    }
    setDeleting([]);

    change.mutate(
      { action, targets },
      {
        onSuccess: ({ failed, firstError }) => {
          setSelection(new Set(failed));
          if (failed.length)
            Alert.alert(
              `Failed to ${action} ${failed.length} of ${targets.length}`,
              errorMessage(firstError, "Refresh and try again."),
            );
        },
      },
    );
  }

  if (notFound) {
    return (
      <SafeAreaView edges={["top"]} className="flex-1 bg-background">
        <TopBar onBack={goBack} />
        <EmptyState
          icon={FolderX}
          title="Project not found"
          message="It may have been deleted from another device."
          action={{ label: "Back to projects", onPress: goBack }}
        />
      </SafeAreaView>
    );
  }

  const empty = () => {
    if (projectUnavailable)
      return (
        <ListNotice
          title="Couldn’t load project"
          message={errorMessage(
            projectQuery.error,
            "Check your connection and try again.",
          )}
          action={retry}
        />
      );
    switch (listState) {
      case "offline":
        return (
          <ListNotice
            title="You’re offline"
            message="Sessions will load when you reconnect."
          />
        );
      case "loading":
        return <SessionSkeleton />;
      case "error":
        return (
          <ListNotice
            title="Couldn’t load sessions"
            message={errorMessage(
              sessionsQuery.error,
              "Check your connection and try again.",
            )}
            action={retry}
          />
        );
      case "noMatches":
        return (
          <ListNotice
            title="No matching sessions"
            message={`No results for “${query}” in this view.`}
            action={{ label: "Clear search", onPress: () => setSearch("") }}
          />
        );
      case "filtered":
        return (
          <ListNotice
            title={
              filter === "pull_request"
                ? "No open or draft pull requests"
                : `No ${filter} sessions`
            }
            action={{
              label: "Show all sessions",
              onPress: () => setFilter("all"),
            }}
          />
        );
      case "empty":
        return (
          <ListNotice
            title="No sessions yet"
            message={
              projectId
                ? "Start a coding session in this project."
                : "Choose a project to start your first coding session."
            }
          />
        );
      default:
        return undefined;
    }
  };
  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <PageGradient />
      {pending ? (
        <HStack className="min-h-14 items-center justify-center gap-2">
          <ActivityIndicator />
          <Text className="text-sm">
            {change.isPaused ? "Waiting to reconnect…" : "Updating sessions…"}
          </Text>
        </HStack>
      ) : selecting ? (
        <HStack className="min-h-14 items-center gap-2 border-b border-border px-3">
          <IconButton
            icon={X}
            label="Cancel selection"
            onPress={clear}
            variant="ghost"
          />
          <Text className="flex-1 font-sans-semibold text-sm">
            {selected.length} selected
          </Text>
          <IconButton
            icon={ListChecks}
            label="Select all loaded sessions"
            onPress={() => setSelection(new Set(sessions.map((s) => s.id)))}
          />
          {selected.some((s) => !s.starred) ? (
            <IconButton
              disabled={offline}
              icon={Star}
              label="Star selected"
              onPress={() =>
                apply(
                  "star",
                  selected.filter((s) => !s.starred),
                )
              }
            />
          ) : null}
          {selected.some((s) => s.starred) ? (
            <IconButton
              disabled={offline}
              icon={StarOff}
              label="Unstar selected"
              onPress={() =>
                apply(
                  "unstar",
                  selected.filter((s) => s.starred),
                )
              }
            />
          ) : null}
          <IconButton
            disabled={offline}
            icon={Trash2}
            label="Delete selected"
            onPress={() => apply("delete", selected)}
          />
        </HStack>
      ) : projectId ? (
        <TopBar
          onBack={goBack}
          project={project}
          loading={projectQuery.isPending}
          onToggleStar={offline ? undefined : toggleStar}
          hapticsEnabled={haptics}
        />
      ) : null}
      {deleting.length ? (
        <BottomSheet close={() => setDeleting([])}>
          <VStack className="gap-3 py-5">
            <Text className="font-sans-semibold text-lg" numberOfLines={3}>
              {deleting.length === 1
                ? `Delete “${deleting[0].title.trim() || "Untitled session"}”?`
                : `Delete ${deleting.length} sessions?`}
            </Text>
            <Text className="text-sm leading-5 text-muted-foreground">
              This stops running turns and permanently removes the selected
              sessions, sandboxes and workspaces.
            </Text>
            <HStack className="gap-3 pt-2">
              <Pressable
                accessibilityRole="button"
                onPress={() => setDeleting([])}
                className="min-h-12 flex-1 items-center justify-center rounded-xl bg-secondary active:opacity-70"
              >
                <Text className="font-sans-medium text-sm">Cancel</Text>
              </Pressable>
              <Pressable
                accessibilityRole="button"
                onPress={() => apply("delete", deleting, true)}
                className="min-h-12 flex-1 items-center justify-center rounded-xl bg-destructive active:opacity-70"
              >
                <Text className="font-sans-semibold text-sm text-primary-foreground">
                  Delete
                </Text>
              </Pressable>
            </HStack>
          </VStack>
        </BottomSheet>
      ) : null}
      <OptionSheet<SessionAction | "select">
        isOpen={!!menu}
        onClose={() => setMenu(null)}
        title={menu?.title.trim() || "Untitled session"}
        hapticsEnabled={haptics}
        options={[
          { id: "select", label: "Select" },
          menu?.starred
            ? { id: "unstar", label: "Unstar" }
            : { id: "star", label: "Star" },
          { id: "delete", label: "Delete session", destructive: true },
        ]}
        onChange={(action) => {
          if (menu) {
            if (action === "select") toggle(menu.id);
            else apply(action, [menu]);
          }
        }}
      />
      {!selecting && !pending ? (
        <ListToolbar
          title={projectId ? undefined : "Sessions"}
          trailing={
            !projectId && (
              <IconButton
                icon={Folder}
                label="Browse projects"
                onPress={() => router.push("/projects")}
              />
            )
          }
          placeholder="Search sessions"
          search={search}
          onSearch={setSearch}
          busy={!offline && searchBusy}
          filter={{
            options: FILTERS,
            value: filter,
            change: (v: TimelineFilter) => {
              clear();
              setFilter(v);
            },
          }}
          sort={{
            options: SORT_OPTIONS,
            value: sort,
            change: (v: SessionSort) => {
              clear();
              setSort(v);
            },
          }}
        />
      ) : null}
      <SectionList
        sections={sections}
        keyExtractor={(s) => s.id}
        renderItem={({ item }) => (
          <View className="mx-4">
            <SwipeRow
              disabled={offline || pending || searchBusy || selecting}
              starred={item.starred}
              onStar={() => apply(item.starred ? "unstar" : "star", [item])}
              onDelete={() => apply("delete", [item])}
            >
              <SessionRow
                offline={offline}
                onOpen={() => openSession(item.project_id, item.id)}
                session={item}
                time={sessionTime(item, sort)}
                selecting={selecting}
                selected={selection.has(item.id)}
                disabled={pending || searchBusy || (offline && !selecting)}
                onSelect={() => toggle(item.id)}
                onMenu={() => {
                  Keyboard.dismiss();
                  setMenu(item);
                }}
              />
            </SwipeRow>
          </View>
        )}
        renderSectionHeader={({ section }) => (
          <DayHeading title={section.title} />
        )}
        stickySectionHeadersEnabled={false}
        keyboardShouldPersistTaps="handled"
        keyboardDismissMode="on-drag"
        onEndReached={loadMore}
        onEndReachedThreshold={0.6}
        showsVerticalScrollIndicator={false}
        contentContainerStyle={{ paddingBottom: 112, flexGrow: 1 }}
        refreshControl={
          <RefreshControl
            enabled={!offline}
            refreshing={!offline && refreshing}
            onRefresh={onRefresh}
            tintColor={themeColors.mutedForeground}
            colors={[themeColors.mutedForeground]}
            progressBackgroundColor={themeColors.card}
          />
        }
        ListHeaderComponent={
          <VStack>
            {project?.description ? (
              <Text
                className="px-4 pt-2 text-[13px] leading-[18px] text-muted-foreground"
                numberOfLines={3}
              >
                {project.description}
              </Text>
            ) : null}
            {offline && listState === "rows" ? (
              <ListNotice
                inline
                title="Offline · Showing cached sessions"
                message="Reconnect to open or update a session."
              />
            ) : !offline && refreshFailed && !projectUnavailable ? (
              <ListNotice
                inline
                title={
                  projectQuery.isError
                    ? "Couldn’t refresh project"
                    : "Couldn’t refresh sessions"
                }
                message={
                  sessions.length
                    ? "Showing the last available results."
                    : undefined
                }
                action={retry}
              />
            ) : null}
            {star.isError && (
              <ListNotice
                inline
                title="Couldn’t update project star"
                action={{ label: "Dismiss", onPress: star.reset }}
              />
            )}
          </VStack>
        }
        ListEmptyComponent={empty()}
        ListFooterComponent={
          listState === "rows" && !offline && !searchBusy ? (
            sessionsQuery.isFetchNextPageError ? (
              <ListNotice
                inline
                title="Couldn’t load more sessions"
                action={{ label: "Retry", onPress: () => void fetchNextPage() }}
              />
            ) : (
              <PageFooter
                loading={isFetchingNextPage}
                hasMore={canPage}
                onLoadMore={loadMore}
              />
            )
          ) : undefined
        }
      />
      {!pending && !selecting && !offline && (!projectId || project) ? (
        <NewSession project={project} extended={listState === "empty"} />
      ) : null}
    </SafeAreaView>
  );
}

/* ─── Navigation bar ───────────────────────────────────────────────────── */
