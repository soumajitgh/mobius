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
import {
  RefreshControl,
  SectionList,
  View,
  type NativeScrollEvent,
  type NativeSyntheticEvent,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ErrorSnackbar } from "@/components/error-snackbar";
import {
  GroupedRow,
  GroupHeader,
  GroupSeparator,
  GroupSurface,
} from "@/components/grouped-list";
import { IconButton } from "@/components/icon-button";
import { OptionSheet, type Option } from "@/components/option-sheet";
import { SearchField } from "@/components/search-field";
import { Button, ButtonIcon, ButtonText } from "@/components/ui/button";
import { HStack } from "@/components/ui/hstack";
import { Skeleton } from "@/components/ui/skeleton";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { fontFamilies, themeColors } from "@/core/theme/tokens";

import {
  dateGroup,
  relativeTime,
  repositoryName,
  repositoryWebUrl,
  spokenTime,
} from "./format";
import { EmptyState, PageFooter, SkeletonRows } from "./list-parts";
import { PullRequestMark, sessionState, StatusDot } from "./status";
import {
  useProject,
  useProjectSessions,
  useSessionHighlights,
  useStarProject,
  type Project,
  type ProjectSession,
  type SessionSort,
} from "./use-projects";

const SEARCH_DEBOUNCE_MS = 250;
// Session rows: 16pt padding + 8pt dot + 12pt gap. Hairlines start at the
// title.
const SESSION_INSET = 36;
// The top bar lifts onto a surface once the content scrolls under it.
const LIFT_AFTER_PX = 8;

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
  const [sort, setSort] = useState<SessionSort>("recent");
  const [sortOpen, setSortOpen] = useState(false);
  const [lifted, setLifted] = useState(false);
  const query = useDebounced(search.trim(), SEARCH_DEBOUNCE_MS);
  const searching = query.length > 0;

  const projectQuery = useProject(projectId);
  const highlights = useSessionHighlights(projectId);
  const sessionsQuery = useProjectSessions(projectId, { query, sort });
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
      await Promise.all([
        projectQuery.refetch(),
        sessionsQuery.refetch(),
        highlights.refetch(),
      ]);
    } finally {
      setRefreshing(false);
    }
  }, [projectQuery, sessionsQuery, highlights]);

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

  const onScroll = useCallback((e: NativeSyntheticEvent<NativeScrollEvent>) => {
    const next = e.nativeEvent.contentOffset.y > LIFT_AFTER_PX;
    setLifted((prev) => (prev === next ? prev : next));
  }, []);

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
        <TopBar onBack={goBack} lifted={false} />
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
  const listCount = searching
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
        lifted={lifted}
        title={lifted ? project?.name : undefined}
        starred={project?.starred}
        onToggleStar={project ? toggleStar : undefined}
        repositoryUrl={project?.repository_url}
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
            className="px-4 pt-5 pb-2 font-sans-medium text-xs text-muted-foreground"
          >
            {section.title}
          </Text>
        )}
        stickySectionHeadersEnabled={false}
        onScroll={onScroll}
        scrollEventThrottle={32}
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
            {project ? (
              <ProjectHeader project={project} />
            ) : projectQuery.isError ? (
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
            ) : (
              <ProjectHeaderSkeleton />
            )}

            {searching ? null : <Highlights highlights={highlights} />}

            <GroupHeader title="All sessions" count={listCount} />
            <HStack className="items-center gap-2 px-4 pb-1">
              <SearchField
                value={search}
                onChangeText={setSearch}
                placeholder="Search sessions"
                busy={searching && searchBusy}
              />
              <Button
                variant="outline"
                onPress={() => setSortOpen(true)}
                accessibilityLabel={`Sorted by ${currentSort.label}. Change sort order.`}
                className="h-10 rounded-xl border-border bg-card px-3"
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
          </VStack>
        }
        ListEmptyComponent={
          sessionsQuery.isPending ? (
            <View className="pt-4">
              <SkeletonRows count={6} compact />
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
              message={`No session titles contain “${query}”.`}
              action={{ label: "Clear search", onPress: () => setSearch("") }}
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
              total={sessions.length}
              noun={["session", "sessions"]}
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

/**
 * Top bar: back to projects, then the star and open-in-browser actions. It
 * sits flat on the page at rest and lifts onto a surface with a hairline
 * and shadow once content scrolls beneath it, showing the project name.
 */
function TopBar({
  onBack,
  lifted,
  title,
  starred,
  onToggleStar,
  repositoryUrl,
  hapticsEnabled = false,
}: {
  onBack: () => void;
  lifted: boolean;
  title?: string;
  starred?: boolean;
  onToggleStar?: () => void;
  repositoryUrl?: string;
  hapticsEnabled?: boolean;
}) {
  const webUrl = repositoryUrl ? repositoryWebUrl(repositoryUrl) : null;
  return (
    <HStack
      className={`z-10 h-14 items-center gap-2 border-b px-2 ${
        lifted ? "border-border bg-card" : "border-transparent bg-background"
      }`}
      style={
        lifted
          ? {
              shadowColor: "#000000",
              shadowOpacity: 0.4,
              shadowRadius: 10,
              shadowOffset: { width: 0, height: 4 },
              elevation: 6,
            }
          : undefined
      }
    >
      <Button
        variant="ghost"
        onPress={onBack}
        accessibilityLabel="Back to projects"
        className="h-10 gap-0.5 rounded-full pr-3 pl-1.5"
      >
        <ButtonIcon
          as={ChevronLeft}
          height={22}
          width={22}
          color={themeColors.foreground}
        />
        <ButtonText className="text-[15px]">Projects</ButtonText>
      </Button>
      <Text
        numberOfLines={1}
        className="flex-1 text-center font-sans-semibold text-[15px] text-foreground"
      >
        {title ?? ""}
      </Text>
      <HStack className="items-center gap-2 pr-1">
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
        {onToggleStar ? (
          <IconButton
            icon={Star}
            label={starred ? "Unstar project" : "Star project"}
            active={Boolean(starred)}
            activeColor={themeColors.statusQueued}
            onPress={onToggleStar}
          />
        ) : null}
      </HStack>
    </HStack>
  );
}

/* ─── Project header ───────────────────────────────────────────────────── */

function ProjectHeader({ project }: { project: Project }) {
  const repo = repositoryName(project.repository_url);
  return (
    <VStack className="gap-1.5 px-4 pt-2">
      <Text
        accessibilityRole="header"
        numberOfLines={2}
        style={{
          fontFamily: fontFamilies.sansBold,
          fontSize: 28,
          lineHeight: 32,
          letterSpacing: 28 * -0.04,
          color: themeColors.foreground,
        }}
      >
        {project.name}
      </Text>
      <Text
        numberOfLines={1}
        className={`font-mono text-xs ${
          repo ? "text-muted-foreground" : "text-muted-foreground/60"
        }`}
      >
        {repo ?? "No repository"}
      </Text>
      {project.description ? (
        <Text
          className="pt-1.5 text-[13px] leading-5 text-muted-foreground"
          numberOfLines={3}
        >
          {project.description}
        </Text>
      ) : null}
    </VStack>
  );
}

function ProjectHeaderSkeleton() {
  return (
    <VStack className="gap-2 px-4 pt-2" accessibilityLabel="Loading project">
      <Skeleton className="h-7 w-1/2 rounded bg-secondary" />
      <Skeleton className="h-3 w-1/3 rounded bg-secondary/70" />
    </VStack>
  );
}

/* ─── Quick access ─────────────────────────────────────────────────────── */

/**
 * Up to three sessions each that are working, have an open pull request, or
 * stopped most recently, so recent work is one glance away. Empty groups are
 * left out.
 */
function Highlights({
  highlights,
}: {
  highlights: ReturnType<typeof useSessionHighlights>;
}) {
  if (highlights.isPending) {
    return (
      <VStack>
        <GroupHeader title="Recent" />
        <SkeletonRows count={3} compact />
      </VStack>
    );
  }
  const groups = [
    { title: "Active", sessions: highlights.active },
    { title: "Pull requests", sessions: highlights.pullRequests },
    { title: "Recently stopped", sessions: highlights.stopped },
  ].filter((g) => g.sessions.length > 0);
  return (
    <VStack>
      {groups.map((group) => (
        <VStack key={group.title}>
          <GroupHeader title={group.title} />
          <GroupSurface>
            {group.sessions.map((s, i) => (
              <View key={s.id}>
                {i > 0 ? <GroupSeparator inset={SESSION_INSET} /> : null}
                <SessionRow session={s} time={s.updated_at} />
              </View>
            ))}
          </GroupSurface>
        </VStack>
      ))}
    </VStack>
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
      className="min-h-12 justify-center px-4 py-3"
    >
      <HStack className="items-center gap-3">
        <StatusDot
          color={state.color}
          filled={state.filled}
          pulse={state.pulse}
        />
        <HStack className="min-w-0 flex-1 items-center gap-1.5">
          <Text
            numberOfLines={1}
            className={`shrink text-[15px] ${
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
        <Text className="min-w-[28px] text-right font-mono text-[11px] text-muted-foreground">
          {relativeTime(time)}
        </Text>
      </HStack>
      {failed && session.last_error ? (
        <Text
          numberOfLines={1}
          className="pt-0.5 pl-5 text-[11px]"
          style={{ color: themeColors.destructive }}
        >
          {session.last_error}
        </Text>
      ) : null}
    </VStack>
  );
}
