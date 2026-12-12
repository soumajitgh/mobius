import * as Haptics from "expo-haptics";
import * as Linking from "expo-linking";
import { useRouter } from "expo-router";
import {
  ArrowUpDown,
  ArrowUpRight,
  ChevronLeft,
  CloudOff,
  FolderX,
  MessageSquareDashed,
  SearchX,
  Star,
} from "lucide-react-native";
import React, { useCallback, useEffect, useMemo, useState } from "react";
import { RefreshControl, SectionList, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ErrorSnackbar } from "@/components/error-snackbar";
import { GroupedRow, GroupHeader } from "@/components/grouped-list";
import { IconButton } from "@/components/icon-button";
import { OptionSheet, type Option } from "@/components/option-sheet";
import { SearchField } from "@/components/search-field";
import { SegmentedControl } from "@/components/segmented-control";
import { Button, ButtonIcon, ButtonText } from "@/components/ui/button";
import { HStack } from "@/components/ui/hstack";
import { Skeleton } from "@/components/ui/skeleton";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

import {
  dateGroup,
  repositoryName,
  repositoryWebUrl,
  sessionClock,
  spokenTime,
} from "./format";
import {
  EmptyState,
  PageFooter,
  SESSION_INSET,
  SkeletonRows,
} from "./list-parts";
import { ProjectIdentity } from "./project-identity";
import { PullRequestMark, sessionState, StatusDot } from "./status";
import {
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

const SORT_OPTIONS: readonly (Option<SessionSort> & { short: string })[] = [
  { id: "recent", label: "Recent activity", short: "Recent" },
  { id: "newest", label: "Newest first", short: "Newest" },
  { id: "oldest", label: "Oldest first", short: "Oldest" },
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

/** The time a session is grouped and labelled by under a sort order. */
function sessionTime(s: ProjectSession, sort: SessionSort): string {
  return sort === "recent" ? s.updated_at : s.created_at;
}

export function ProjectScreen({ projectId }: { projectId: string }) {
  const router = useRouter();
  const { settings } = useSettings();
  const haptics = settings.hapticsEnabled;

  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<TimelineFilter>("all");
  const [sort, setSort] = useState<SessionSort>("recent");
  const [sortOpen, setSortOpen] = useState(false);
  const query = useDebounced(search.trim(), SEARCH_DEBOUNCE_MS);
  const searching = query.length > 0;

  const projectQuery = useProject(projectId);
  const sessionsQuery = useProjectSessions(projectId, {
    query,
    sort,
    filter: filter === "all" ? undefined : filter,
  });
  const star = useStarProject(projectId);
  const { sessions, fetchNextPage, hasNextPage, isFetchingNextPage } =
    sessionsQuery;
  const [refreshing, setRefreshing] = useState(false);
  const [dismissedError, setDismissedError] = useState<unknown>(null);

  const project = projectQuery.data;
  const notFound =
    isApiError(projectQuery.error) && projectQuery.error.status === 404;

  const onRefresh = useCallback(async () => {
    setRefreshing(true);
    try {
      await Promise.all([projectQuery.refetch(), sessionsQuery.refetch()]);
    } finally {
      setRefreshing(false);
    }
  }, [projectQuery, sessionsQuery]);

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

  const loadMore = useCallback(() => {
    if (
      hasNextPage &&
      !isFetchingNextPage &&
      !sessionsQuery.isFetchNextPageError
    ) {
      void fetchNextPage();
    }
  }, [
    fetchNextPage,
    hasNextPage,
    isFetchingNextPage,
    sessionsQuery.isFetchNextPageError,
  ]);

  // Day groups, as in mail and chat history lists. Sessions arrive sorted,
  // so equal labels are always adjacent.
  const sections = useMemo(() => {
    const out: { title: string; data: ProjectSession[] }[] = [];
    for (const s of sessions) {
      const title = dateGroup(sessionTime(s, sort));
      const last = out[out.length - 1];
      if (last && last.title === title) last.data.push(s);
      else out.push({ title, data: [s] });
    }
    return out;
  }, [sessions, sort]);

  const error = projectQuery.error ?? sessionsQuery.error ?? star.error;
  const snackbar =
    error &&
    !notFound &&
    (project || sessions.length > 0) &&
    error !== dismissedError
      ? errorMessage(error, "Could not refresh the project.")
      : null;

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

  const more = Boolean(hasNextPage);
  const listCount =
    searching || filter !== "all"
      ? `${sessions.length}${more ? "+" : ""}`
      : (project?.session_count ?? sessions.length);
  // A new search keeps the previous results on screen until it loads.
  const searchBusy = sessionsQuery.isPlaceholderData || search.trim() !== query;
  const currentSort =
    SORT_OPTIONS.find((o) => o.id === sort) ?? SORT_OPTIONS[0];

  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <TopBar
        onBack={goBack}
        project={project}
        loading={projectQuery.isPending}
        onToggleStar={toggleStar}
        hapticsEnabled={haptics}
      />
      <SectionList
        sections={sections}
        keyExtractor={(s) => s.id}
        renderItem={({ item, index, section }) => (
          <GroupedRow
            index={index}
            count={section.data.length}
            separatorInset={SESSION_INSET}
          >
            <SessionRow session={item} time={sessionTime(item, sort)} />
          </GroupedRow>
        )}
        renderSectionHeader={({ section }) => (
          <Text
            accessibilityRole="header"
            className="px-4 pt-3.5 pb-1.5 font-sans-medium text-xs text-muted-foreground"
          >
            {section.title}
          </Text>
        )}
        stickySectionHeadersEnabled={false}
        keyboardShouldPersistTaps="handled"
        keyboardDismissMode="on-drag"
        onEndReached={loadMore}
        onEndReachedThreshold={0.6}
        showsVerticalScrollIndicator={false}
        contentContainerStyle={{ paddingBottom: 32, flexGrow: 1 }}
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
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
            {!project && projectQuery.isError ? (
              <EmptyState
                icon={CloudOff}
                title="Couldn't load project"
                message={errorMessage(
                  projectQuery.error,
                  "Could not load the project.",
                )}
                action={{
                  label: "Try again",
                  onPress: () => void projectQuery.refetch(),
                }}
              />
            ) : null}

            <GroupHeader
              title="Sessions"
              count={
                searchBusy || sessionsQuery.isPending || sessionsQuery.isError
                  ? undefined
                  : listCount
              }
            />
            <VStack className="gap-2 px-4">
              <HStack className="items-center gap-2">
                <SearchField
                  value={search}
                  onChangeText={setSearch}
                  placeholder="Search sessions"
                  busy={searchBusy}
                />
                <Button
                  variant="outline"
                  onPress={() => setSortOpen(true)}
                  accessibilityLabel={`Sorted by ${currentSort.label}. Change sort order.`}
                  className="h-11 rounded-xl border-border bg-card px-3 shadow-none dark:bg-card"
                >
                  <ButtonIcon
                    as={ArrowUpDown}
                    height={14}
                    width={14}
                    color={themeColors.mutedForeground}
                  />
                  <ButtonText className="font-sans-medium text-[13px]">
                    {currentSort.short}
                  </ButtonText>
                </Button>
              </HStack>
              <SegmentedControl<TimelineFilter>
                options={FILTERS}
                value={filter}
                onChange={setFilter}
                hapticsEnabled={haptics}
              />
            </VStack>
          </VStack>
        }
        ListEmptyComponent={
          sessionsQuery.isPending || searchBusy ? (
            <View className="pt-4">
              <SkeletonRows count={6} sessions />
            </View>
          ) : sessionsQuery.isError ? (
            <EmptyState
              icon={CloudOff}
              title="Couldn't load sessions"
              message={errorMessage(
                sessionsQuery.error,
                "Could not load sessions.",
              )}
              action={{
                label: "Try again",
                onPress: () => void sessionsQuery.refetch(),
              }}
            />
          ) : searching ? (
            <EmptyState
              icon={SearchX}
              title="No matches"
              message={`No titles in this view match “${query}”.`}
              action={{ label: "Clear search", onPress: () => setSearch("") }}
            />
          ) : filter !== "all" ? (
            <EmptyState
              icon={MessageSquareDashed}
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
          ) : (
            <EmptyState
              icon={MessageSquareDashed}
              title="No sessions yet"
              message="Sessions started for this project will appear here."
            />
          )
        }
        ListFooterComponent={
          sessions.length > 0 ? (
            <PageFooter
              loading={isFetchingNextPage}
              hasMore={more}
              onLoadMore={() => void fetchNextPage()}
            />
          ) : undefined
        }
      />
      <OptionSheet
        isOpen={sortOpen}
        onClose={() => setSortOpen(false)}
        title="Sort sessions"
        options={SORT_OPTIONS}
        value={sort}
        onChange={setSort}
        hapticsEnabled={haptics}
      />
      <ErrorSnackbar
        message={snackbar}
        onRetry={() => void onRefresh()}
        onDismiss={() => setDismissedError(error)}
      />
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

/**
 * One compact, single-line session: status dot, title, star, pull request
 * and time. A failed session adds its error underneath. Rows are not
 * tappable until session pages exist.
 */
function SessionRow({
  session,
  time,
}: {
  session: ProjectSession;
  time: string;
}) {
  const state = sessionState(session);
  const failed = session.status === "failed";
  const title = session.title.trim();

  const label = [
    title || "Untitled session",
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
    <VStack
      accessible
      accessibilityLabel={label}
      className="min-h-11 justify-center px-3 py-2"
    >
      <HStack className="items-center gap-2.5">
        <StatusDot
          color={state.color}
          filled={state.filled}
          pulse={state.pulse}
        />
        <HStack className="min-w-0 flex-1 items-center gap-1.5">
          <Text
            numberOfLines={1}
            className={`shrink font-sans-medium text-[14px] ${
              title ? "text-foreground" : "text-muted-foreground"
            }`}
          >
            {title || "Untitled session"}
          </Text>
          {session.starred ? (
            <Star
              size={11}
              strokeWidth={2}
              color={themeColors.statusQueued}
              fill={themeColors.statusQueued}
            />
          ) : null}
        </HStack>
        {session.pull_request ? (
          <PullRequestMark pr={session.pull_request} />
        ) : null}
        <Text className="text-right font-mono text-xs text-muted-foreground">
          {sessionClock(time)}
        </Text>
      </HStack>
      {failed && session.last_error ? (
        <Text
          numberOfLines={1}
          className="pt-1 pl-[18px] text-xs"
          style={{ color: themeColors.destructive }}
        >
          {session.last_error}
        </Text>
      ) : null}
    </VStack>
  );
}
