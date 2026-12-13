import { onlineManager } from "@tanstack/react-query";
import * as Haptics from "expo-haptics";
import * as Linking from "expo-linking";
import { useRouter, useFocusEffect } from "expo-router";
import {
  ArrowUpRight,
  ChevronLeft,
  EllipsisVertical,
  CircleCheck,
  Circle,
  X,
  ListChecks,
  Trash2,
  StarOff,
  FolderX,
  Star,
} from "lucide-react-native";
import React, {
  useCallback,
  useEffect,
  useMemo,
  useState,
  useSyncExternalStore,
} from "react";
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

import { BottomSheet } from "@/components/bottom-sheet";
import { SessionNotice } from "./session-list-state";
import {
  groupSessions,
  sessionTime,
  sessionClock,
  sessionListState,
} from "./session-list";
import { IconButton } from "@/components/icon-button";
import { OptionSheet, type Option } from "@/components/option-sheet";
import { ListToolbar } from "@/components/list-toolbar";
import { SwipeRow } from "./swipe-row";
import { NewSession, useOpenSession } from "./session-navigation";
import { HStack } from "@/components/ui/hstack";
import { Skeleton } from "@/components/ui/skeleton";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

import { repositoryName, repositoryWebUrl, spokenTime } from "./format";
import { EmptyState, PageFooter, SessionSkeleton } from "./list-parts";
import { ProjectIdentity } from "./project-identity";
import { PullRequestMark, sessionState, StatusDot } from "./status";
import {
  useChangeSessions,
  type SessionAction,
  useProject,
  useProjectSessions,
  useStarProject,
  type Project,
  type ProjectSession,
  type SessionFilter,
  type SessionSort,
} from "./use-projects";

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

const subscribeOnline = (listener: () => void) =>
  onlineManager.subscribe(listener);
const isOnline = () => onlineManager.isOnline();

// Regroup cached results after midnight, including when returning from background.
function localMidnight() {
  return new Date().setHours(0, 0, 0, 0);
}
function useLocalDay() {
  const [day, setDay] = useState(localMidnight);
  useFocusEffect(
    useCallback(() => {
      const update = () => setDay(localMidnight());
      update();
      const timer = setInterval(update, 60_000);
      return () => clearInterval(timer);
    }, []),
  );
  return day;
}

export function ProjectScreen({
  projectId = "",
  initialFilter = "all",
}: {
  projectId?: string;
  initialFilter?: "all" | "active";
}) {
  const router = useRouter();
  const online = useSyncExternalStore(subscribeOnline, isOnline, isOnline);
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
        <SessionNotice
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
          <SessionNotice
            title="You’re offline"
            message="Sessions will load when you reconnect."
          />
        );
      case "loading":
        return <SessionSkeleton />;
      case "error":
        return (
          <SessionNotice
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
          <SessionNotice
            title="No matching sessions"
            message={`No results for “${query}” in this view.`}
            action={{ label: "Clear search", onPress: () => setSearch("") }}
          />
        );
      case "filtered":
        return (
          <SessionNotice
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
          <SessionNotice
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
      <View
        pointerEvents="none"
        style={{
          position: "absolute",
          left: 0,
          right: 0,
          top: 0,
          height: 126,
          backgroundImage: "linear-gradient(178deg, #1e1e24, #10111400)",
        }}
      />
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
          <View className="flex-row items-center gap-3 px-4 pt-5 pb-1">
            <Text
              accessibilityRole="header"
              className="font-sans-medium text-[13px] text-muted-foreground"
            >
              {section.title}
            </Text>
            <View className="flex-1 h-px bg-border" />
          </View>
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
              <SessionNotice
                inline
                title="Offline · Showing cached sessions"
                message="Reconnect to open or update a session."
              />
            ) : !offline && refreshFailed && !projectUnavailable ? (
              <SessionNotice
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
              <SessionNotice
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
              <SessionNotice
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

function TopBar({
  onBack,
  project,
  loading,
  onToggleStar,
  hapticsEnabled = false,
}: {
  onBack: () => void;
  project?: Project;
  loading?: boolean;
  onToggleStar?: () => void;
  hapticsEnabled?: boolean;
}) {
  const webUrl = project ? repositoryWebUrl(project.repository_url) : null;
  return (
    <HStack className="min-h-14 items-center gap-2 border-b border-border pl-2 pr-4 py-2">
      <IconButton
        variant="ghost"
        icon={ChevronLeft}
        label="Back to projects"
        onPress={onBack}
      />
      {project ? (
        <ProjectIdentity
          project={project}
          repo={repositoryName(project.repository_url)}
          detail
        />
      ) : loading ? (
        <VStack className="flex-1 gap-1.5">
          <Skeleton className="h-4 w-1/2 rounded bg-secondary" />
          <Skeleton className="h-3 w-2/3 rounded bg-secondary" />
        </VStack>
      ) : (
        <Text className="flex-1 font-sans-semibold text-base">Projects</Text>
      )}
      {webUrl ? (
        <IconButton
          icon={ArrowUpRight}
          role="link"
          label="Open repository in browser"
          onPress={() => {
            if (hapticsEnabled) {
              void Haptics.selectionAsync().catch(() => undefined);
            }
            void Linking.openURL(webUrl);
          }}
        />
      ) : null}
      {project && onToggleStar ? (
        <IconButton
          icon={Star}
          label={project.starred ? "Unstar project" : "Star project"}
          active={project.starred}
          activeColor={themeColors.statusQueued}
          onPress={onToggleStar}
        />
      ) : null}
    </HStack>
  );
}

/* ─── Session row ──────────────────────────────────────────────────────── */

function SessionRow({
  session,
  offline,
  time,
  selecting,
  selected,
  disabled,
  onOpen,
  onSelect,
  onMenu,
}: {
  selecting: boolean;
  selected: boolean;
  disabled: boolean;
  onOpen: () => void;
  onSelect: () => void;
  onMenu: () => void;
  session: ProjectSession;
  offline: boolean;
  time: string;
}) {
  const state = sessionState(session);
  const failed = session.status === "failed";
  const title = session.title.trim();

  const label = [
    title || "Untitled session",
    session.project_name,
    state.label,
    session.starred ? "starred" : null,
    session.pull_request
      ? `pull request ${session.pull_request.number}, ${session.pull_request.state}`
      : null,
    failed && session.last_error ? session.last_error : null,
    spokenTime(time),
  ]
    .filter(Boolean)
    .join(", ");

  return (
    <HStack className="items-center">
      <Pressable
        accessibilityRole={selecting ? "checkbox" : "link"}
        accessibilityHint={
          selecting || offline
            ? undefined
            : "Open session. Long press to select."
        }
        accessibilityState={selecting ? { checked: selected } : undefined}
        accessibilityLabel={label}
        disabled={disabled}
        onPress={selecting ? onSelect : onOpen}
        onLongPress={offline ? undefined : onSelect}
        className="min-h-16 flex-1 flex-row items-center gap-3 py-2.5 active:opacity-60"
      >
        {selecting &&
          (selected ? (
            <CircleCheck size={18} color={themeColors.primary} />
          ) : (
            <Circle size={18} color={themeColors.mutedForeground} />
          ))}
        <View className="min-w-0 flex-1 gap-1">
          <HStack className="items-center gap-1.5">
            <Text
              numberOfLines={1}
              className={`shrink font-sans-medium text-[15px] leading-5 ${title ? "text-foreground" : "text-muted-foreground"}`}
            >
              {title || "Untitled session"}
            </Text>
            {session.starred && (
              <Star
                size={12}
                color={themeColors.statusQueued}
                fill={themeColors.statusQueued}
              />
            )}
          </HStack>
          <HStack className="items-center gap-2">
            <Text
              numberOfLines={1}
              className="shrink font-sans text-[13px] leading-4 text-muted-foreground"
            >
              {session.project_name?.trim() ||
                session.branch ||
                "Unknown project"}
            </Text>
            {state.filled && (
              <HStack className="items-center gap-1.5">
                <StatusDot
                  size={6}
                  color={state.color}
                  filled
                  pulse={state.pulse && !offline}
                />
                <Text
                  className="font-sans-medium text-xs"
                  style={{ color: state.color }}
                >
                  {state.label}
                </Text>
              </HStack>
            )}
            {session.pull_request && (
              <PullRequestMark pr={session.pull_request} />
            )}
          </HStack>
          {failed && session.last_error ? (
            <Text numberOfLines={2} className="text-xs text-destructive">
              {session.last_error}
            </Text>
          ) : null}
        </View>
        <Text
          numberOfLines={1}
          className="font-sans text-xs text-muted-foreground"
          style={{ fontVariant: ["tabular-nums"] }}
        >
          {sessionClock(time)}
        </Text>
      </Pressable>
      {!selecting && !offline && (
        <Pressable
          disabled={disabled}
          accessibilityRole="button"
          accessibilityLabel={`Actions for ${title || "Untitled session"}`}
          onPress={onMenu}
          className="-mr-2 h-11 w-11 items-center justify-center active:opacity-60"
        >
          <EllipsisVertical size={17} color={themeColors.mutedForeground} />
        </Pressable>
      )}
    </HStack>
  );
}
