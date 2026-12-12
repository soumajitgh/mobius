import * as Haptics from "expo-haptics";
import * as Linking from "expo-linking";
import { useRouter } from "expo-router";
import {
  ArrowUpRight,
  ChevronLeft,
  CloudOff,
  FolderX,
  MessageSquareDashed,
  SearchX,
  Star,
} from "lucide-react-native";
import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Pressable, RefreshControl, SectionList, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ErrorSnackbar } from "@/components/error-snackbar";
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
import {
  EmptyState,
  PageFooter,
  SearchField,
  SectionHeader,
  SkeletonRows,
  SortMenu,
  type SortOption,
} from "./list-parts";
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

const SORT_OPTIONS: readonly SortOption<SessionSort>[] = [
  { id: "recent", label: "Recent", detail: "Recent activity" },
  { id: "newest", label: "Newest", detail: "Newest first" },
  { id: "oldest", label: "Oldest", detail: "Oldest first" },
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
  const listCount = searching
    ? `${sessions.length}${more ? "+" : ""}`
    : (project?.session_count ?? sessions.length);
  // A new search keeps the previous results on screen until it loads.
  const searchBusy = sessionsQuery.isPlaceholderData || search.trim() !== query;

  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <TopBar
        onBack={goBack}
        starred={project?.starred}
        onToggleStar={project ? toggleStar : undefined}
        repositoryUrl={project?.repository_url}
        hapticsEnabled={haptics}
      />
      <SectionList
        sections={sections}
        keyExtractor={(s) => s.id}
        renderItem={({ item }) => (
          <SessionRow session={item} time={sessionTime(item, sort)} />
        )}
        renderSectionHeader={({ section }) => (
          <Text
            accessibilityRole="header"
            className="bg-background px-4 pt-4 pb-1 font-sans-medium text-xs text-muted-foreground"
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

            <SectionHeader title="All sessions" count={listCount} />
            <HStack className="items-center gap-2 px-4 pb-1">
              <SearchField
                value={search}
                onChangeText={setSearch}
                placeholder="Search sessions"
                busy={searching && searchBusy}
              />
              <SortMenu
                options={SORT_OPTIONS}
                value={sort}
                onChange={setSort}
                hapticsEnabled={haptics}
              />
            </HStack>
          </VStack>
        }
        ListEmptyComponent={
          sessionsQuery.isPending ? (
            <View className="pt-2">
              <SkeletonRows count={6} inset={16} compact />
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
      <ErrorSnackbar
        message={snackbar}
        onRetry={() => void onRefresh()}
        onDismiss={() => setDismissedError(error)}
      />
    </SafeAreaView>
  );
}

/* ─── Navigation bar ───────────────────────────────────────────────────── */

function IconButton({
  onPress,
  label,
  role = "button",
  selected,
  children,
}: {
  onPress: () => void;
  label: string;
  role?: "button" | "link";
  selected?: boolean;
  children: React.ReactNode;
}) {
  return (
    <Pressable
      onPress={onPress}
      accessibilityRole={role}
      accessibilityLabel={label}
      accessibilityState={selected === undefined ? undefined : { selected }}
      hitSlop={6}
      className="h-10 w-10 items-center justify-center rounded-full active:bg-secondary"
    >
      {children}
    </Pressable>
  );
}

function TopBar({
  onBack,
  starred,
  onToggleStar,
  repositoryUrl,
  hapticsEnabled = false,
}: {
  onBack: () => void;
  starred?: boolean;
  onToggleStar?: () => void;
  repositoryUrl?: string;
  hapticsEnabled?: boolean;
}) {
  const webUrl = repositoryUrl ? repositoryWebUrl(repositoryUrl) : null;
  return (
    <HStack className="h-12 items-center justify-between px-2">
      <Pressable
        onPress={onBack}
        accessibilityRole="button"
        accessibilityLabel="Back to projects"
        hitSlop={8}
        className="h-11 flex-row items-center pr-3 active:opacity-60"
      >
        <ChevronLeft
          size={22}
          strokeWidth={1.75}
          color={themeColors.foreground}
        />
        <Text className="text-[15px] text-foreground">Projects</Text>
      </Pressable>
      <HStack className="items-center">
        {webUrl ? (
          <IconButton
            role="link"
            label="Open repository in browser"
            onPress={() => {
              if (hapticsEnabled) {
                void Haptics.selectionAsync().catch(() => undefined);
              }
              void Linking.openURL(webUrl);
            }}
          >
            <ArrowUpRight
              size={19}
              strokeWidth={1.75}
              color={themeColors.mutedForeground}
            />
          </IconButton>
        ) : null}
        {onToggleStar ? (
          <IconButton
            label={starred ? "Unstar project" : "Star project"}
            selected={Boolean(starred)}
            onPress={onToggleStar}
          >
            <Star
              size={19}
              strokeWidth={1.75}
              color={
                starred ? themeColors.statusQueued : themeColors.mutedForeground
              }
              fill={starred ? themeColors.statusQueued : "transparent"}
            />
          </IconButton>
        ) : null}
      </HStack>
    </HStack>
  );
}

/* ─── Project header ───────────────────────────────────────────────────── */

function ProjectHeader({ project }: { project: Project }) {
  const repo = repositoryName(project.repository_url);
  return (
    <VStack className="gap-1 px-4 pt-1">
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
          className="pt-2 text-[13px] leading-5 text-muted-foreground"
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
        <SectionHeader title="Recent" />
        <SkeletonRows count={3} inset={16} compact />
      </VStack>
    );
  }
  const groups = [
    { title: "Active", sessions: highlights.active },
    { title: "Pull requests", sessions: highlights.pullRequests },
    { title: "Recently stopped", sessions: highlights.stopped },
  ].filter((g) => g.sessions.length > 0);
  if (groups.length === 0) return null;
  return (
    <VStack>
      {groups.map((group) => (
        <VStack key={group.title}>
          <SectionHeader title={group.title} />
          {group.sessions.map((s) => (
            <SessionRow key={s.id} session={s} time={s.updated_at} />
          ))}
        </VStack>
      ))}
      <View style={{ height: 0.5 }} className="mx-4 mt-4 bg-border" />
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
      className="min-h-[44px] justify-center px-4 py-2"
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
          className="pl-5 pt-0.5 text-[11px]"
          style={{ color: themeColors.destructive }}
        >
          {session.last_error}
        </Text>
      ) : null}
    </VStack>
  );
}
