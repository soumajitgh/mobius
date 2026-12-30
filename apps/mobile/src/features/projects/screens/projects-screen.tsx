import * as Haptics from "expo-haptics";
import * as Linking from "expo-linking";
import { useRouter } from "expo-router";
import {
  ChevronLeft,
  ChevronDown,
  ChevronRight,
  EllipsisVertical,
  Star,
} from "lucide-react-native";
import { useQueryClient } from "@tanstack/react-query";
import React, { useCallback, useState, useEffect, useMemo } from "react";
import { Alert, Pressable, RefreshControl, FlatList, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import {
  DayHeading,
  PageGradient,
  ListNotice,
  useOnline,
  useLocalDay,
} from "@/shared/components/list-layout";
import { dateGroup } from "../lib/session-list";
import { OptionSheet } from "@/shared/components/option-sheet";

import { IconButton } from "@/shared/components/icon-button";
import { ListToolbar } from "@/shared/components/list-toolbar";
import { NewSession, useOpenSession } from "../components/session-navigation";
import { VStack } from "@/shared/ui/vstack";
import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

import { repositoryWebUrl, repositoryName } from "../lib/format";
import { PageFooter, SessionSkeleton } from "@/shared/components/list-parts";
import {
  filters,
  sorts,
  visibleProjects,
  projectDate,
  type ProjectFilter,
  type ProjectSort,
} from "../lib/project-controls";
import { SessionPreview } from "../components/session-preview";

import { StatusDot } from "@/shared/components/status";
import {
  projectKeys,
  useStarProject,
  useProjects,
  type Project,
} from "../hooks/use-projects";

function errorMessage(error: unknown): string {
  if (isApiError(error)) return error.message;
  return "Could not load projects.";
}

export function ProjectsScreen() {
  const router = useRouter();
  const openSession = useOpenSession();
  const { settings } = useSettings();
  const query = useProjects();
  const online = useOnline();
  const offline = !online || query.isPaused;
  const today = useLocalDay();
  const {
    projects: loaded,
    running,
    fetchNextPage,
    hasNextPage,
    isFetchingNextPage,
    isFetching,
    isError,
  } = query;
  const cache = useQueryClient();
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<ProjectFilter>("all");
  const [sort, setSort] = useState<ProjectSort>("recent");
  const [expanded, setExpanded] = useState<Set<string> | null>(null);
  const narrowed = !!search.trim() || filter !== "all";
  const needAll = narrowed || sort !== "recent";
  const projects = useMemo(
    () => visibleProjects(loaded, search, filter, sort),
    [loaded, search, filter, sort],
  );
  const openIds = expanded ?? new Set(loaded.length ? [loaded[0].id] : []);
  const headings = useMemo(
    () =>
      projects.map((project) => {
        if (sort === "recent" && project.starred) return "Starred";
        const date = projectDate(project, sort);
        if (date) return dateGroup(date, today);
        return narrowed ? "Matching projects" : "All projects";
      }),
    [projects, sort, narrowed, today],
  );
  const visibleRunning = narrowed
    ? running.filter((item) => projects.some((p) => p.id === item.project_id))
    : running;

  // The API paginates in activity order. Finish loading before declaring
  // a search empty or treating an alternative sort as complete.
  useEffect(() => {
    if (!offline && needAll && hasNextPage && !isFetching && !isError)
      void fetchNextPage();
  }, [
    offline,
    needAll,
    hasNextPage,
    isFetching,
    isError,
    fetchNextPage,
    loaded.length,
  ]);

  function toggle(id: string) {
    if (settings.hapticsEnabled)
      void Haptics.selectionAsync().catch(() => undefined);
    const next = new Set(openIds);
    if (!next.delete(id)) next.add(id);
    setExpanded(next);
  }

  const [refreshing, setRefreshing] = useState(false);

  const onRefresh = useCallback(async () => {
    if (offline || refreshing) return;
    setRefreshing(true);
    try {
      await Promise.all([
        query.refetch(),
        cache.invalidateQueries({ queryKey: projectKeys.running() }),
        cache.invalidateQueries({ queryKey: projectKeys.previews() }),
      ]);
    } finally {
      setRefreshing(false);
    }
  }, [query, cache, offline, refreshing]);

  const open = useCallback(
    (projectId: string, active = false) => {
      if (settings.hapticsEnabled) {
        void Haptics.selectionAsync().catch(() => undefined);
      }
      router.push({
        pathname: "/projects/[projectId]",
        params: { projectId, filter: active ? "active" : undefined },
      });
    },
    [router, settings.hapticsEnabled],
  );

  const loadMore = useCallback(() => {
    if (!offline && !needAll && hasNextPage && !isFetching && !isError) {
      void fetchNextPage();
    }
  }, [offline, needAll, fetchNextPage, hasNextPage, isFetching, isError]);

  const firstLoad =
    query.isPending || (needAll && hasNextPage && !isError && !projects.length);
  const failedEmpty = query.isError && projects.length === 0;
  const retry = {
    label: "Try again",
    onPress: () =>
      query.isFetchNextPageError ? void fetchNextPage() : void onRefresh(),
  };

  return (
    <SafeAreaView edges={["top", "bottom"]} className="flex-1 bg-background">
      <PageGradient />
      <ListToolbar
        title="Projects"
        leading={
          <IconButton
            icon={ChevronLeft}
            label="Back to sessions"
            onPress={() =>
              router.canGoBack() ? router.back() : router.replace("/sessions")
            }
          />
        }
        placeholder="Search projects"
        search={search}
        onSearch={setSearch}
        busy={!offline && needAll && isFetchingNextPage}
        filter={{ options: filters, value: filter, change: setFilter }}
        sort={{ options: sorts, value: sort, change: setSort }}
      />
      <FlatList
        keyboardShouldPersistTaps="handled"
        keyboardDismissMode="on-drag"
        data={projects}
        keyExtractor={(p) => p.id}
        renderItem={({ item, index }) => (
          <>
            {headings[index] !== headings[index - 1] && (
              <DayHeading title={headings[index]} />
            )}
            <ProjectRow
              offline={offline}
              project={item}
              expanded={openIds.has(item.id)}
              onToggle={() => toggle(item.id)}
              open={open}
              hapticsEnabled={settings.hapticsEnabled}
            />
          </>
        )}
        onEndReached={loadMore}
        onEndReachedThreshold={0.6}
        showsVerticalScrollIndicator={false}
        contentContainerStyle={{ paddingBottom: 104, flexGrow: 1 }}
        refreshControl={
          <RefreshControl
            enabled={!offline}
            refreshing={refreshing && !offline}
            onRefresh={onRefresh}
            tintColor={themeColors.mutedForeground}
            colors={[themeColors.mutedForeground]}
            progressBackgroundColor={themeColors.card}
          />
        }
        ListHeaderComponent={
          <>
            {offline && loaded.length > 0 ? (
              <ListNotice
                inline
                title="Offline · Showing cached projects"
                message="Reconnect to open or update a project."
              />
            ) : query.isRefetchError && projects.length > 0 ? (
              <ListNotice
                inline
                title="Couldn’t refresh projects"
                message="Showing the last available results."
                action={retry}
              />
            ) : null}
            {!offline && visibleRunning.length > 0 && (
              <>
                <DayHeading title="Running sessions" />
                {visibleRunning.map((item) => (
                  <Pressable
                    key={item.id}
                    accessibilityRole="link"
                    onPress={() => openSession(item.project_id, item.id)}
                    className="mx-4 min-h-16 flex-row items-center gap-2 active:opacity-70"
                  >
                    <VStack className="flex-1 gap-1">
                      <Text
                        numberOfLines={1}
                        className="font-sans-medium text-[15px] leading-5"
                      >
                        {item.title.trim() || "Untitled session"}
                      </Text>
                      <Text
                        numberOfLines={1}
                        className="text-[13px] text-muted-foreground"
                      >
                        {item.project_name}
                      </Text>
                    </VStack>
                    <StatusDot
                      size={6}
                      filled
                      pulse
                      color={
                        item.lifecycle === "working"
                          ? themeColors.statusBuilding
                          : themeColors.statusQueued
                      }
                    />
                    <Text className="text-xs text-muted-foreground">
                      {item.lifecycle === "working" ? "Working" : "Starting"}
                    </Text>
                  </Pressable>
                ))}
              </>
            )}
          </>
        }
        ListEmptyComponent={
          offline && (!loaded.length || hasNextPage) ? (
            <ListNotice
              title="You’re offline"
              message="Projects will refresh when you reconnect."
            />
          ) : firstLoad ? (
            <SessionSkeleton />
          ) : failedEmpty ? (
            <ListNotice
              title="Couldn’t load projects"
              message={errorMessage(query.error)}
              action={retry}
            />
          ) : narrowed ? (
            <ListNotice
              title="No matching projects"
              action={{
                label: "Clear search and filters",
                onPress: () => {
                  setSearch("");
                  setFilter("all");
                },
              }}
            />
          ) : (
            <ListNotice
              title="No projects yet"
              message="Create a project on the server dashboard to start a session."
            />
          )
        }
        ListFooterComponent={
          projects.length && !offline ? (
            query.isFetchNextPageError ? (
              <ListNotice
                inline
                title="Couldn’t load more projects"
                action={retry}
              />
            ) : (
              <PageFooter
                loading={isFetchingNextPage}
                hasMore={!!hasNextPage && !isFetching}
                onLoadMore={() => void fetchNextPage()}
              />
            )
          ) : undefined
        }
      />
      {!offline && loaded.length > 0 && <NewSession />}
    </SafeAreaView>
  );
}

function ProjectRow({
  offline,
  project,
  expanded,
  onToggle,
  open,
  hapticsEnabled,
}: {
  offline: boolean;
  project: Project;
  expanded: boolean;
  onToggle: () => void;
  open: (id: string, active?: boolean) => void;
  hapticsEnabled: boolean;
}) {
  const [menu, setMenu] = useState(false);
  const star = useStarProject(project.id);
  const url = repositoryWebUrl(project.repository_url);
  const Chevron = expanded ? ChevronDown : ChevronRight;
  const repo = repositoryName(project.repository_url);

  const label = [
    project.name,
    project.starred ? "starred" : null,
    `${project.session_count} sessions`,
    repo ? `repository ${repo}` : "no repository",
    project.default_branch ? `branch ${project.default_branch}` : null,
  ]
    .filter(Boolean)
    .join(", ");

  return (
    <View className="mx-4">
      <HStack className="items-center">
        <Pressable
          onPress={onToggle}
          accessibilityRole="button"
          accessibilityLabel={label}
          accessibilityState={{ expanded }}
          accessibilityHint={
            expanded ? "Collapse sessions" : "Preview recent sessions"
          }
          className="min-h-16 flex-1 flex-row items-center gap-2 py-2.5 active:opacity-70"
        >
          <View className="flex-1 gap-1">
            <HStack className="items-center gap-1.5">
              <Text
                className="shrink font-sans-medium text-[15px] leading-5"
                numberOfLines={1}
              >
                {project.name}
              </Text>
              {project.starred && (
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
                ellipsizeMode="middle"
                className="shrink text-[13px] leading-4 text-muted-foreground"
              >
                {repo || "No repository"}
              </Text>
              {repo && project.default_branch ? (
                <Text
                  numberOfLines={1}
                  className="max-w-[35%] font-mono text-[11px] text-muted-foreground"
                >
                  · {project.default_branch}
                </Text>
              ) : null}
            </HStack>
          </View>
          <Text className="text-xs text-muted-foreground">
            {project.session_count}{" "}
            {project.session_count === 1 ? "session" : "sessions"}
          </Text>
          <Chevron size={15} color={themeColors.mutedForeground} />
        </Pressable>
        {!offline && (
          <Pressable
            accessibilityRole="button"
            accessibilityLabel={`Actions for ${project.name}`}
            onPress={() => setMenu(true)}
            className="-mr-2 h-11 w-11 items-center justify-center active:opacity-60"
          >
            <EllipsisVertical size={17} color={themeColors.mutedForeground} />
          </Pressable>
        )}
        {menu && !offline ? (
          <OptionSheet<"all" | "active" | "star" | "repo">
            isOpen
            onClose={() => setMenu(false)}
            title={project.name}
            hapticsEnabled={hapticsEnabled}
            options={[
              { id: "all", label: "All sessions" },
              { id: "active", label: "Active sessions" },
              {
                id: "star",
                label: project.starred ? "Unstar project" : "Star project",
              },
              ...(url
                ? [{ id: "repo" as const, label: "Open repository" }]
                : []),
            ]}
            onChange={(action) => {
              if (action === "all") open(project.id);
              if (action === "active") open(project.id, true);
              if (action === "repo" && url)
                void Linking.openURL(url).catch(() =>
                  Alert.alert("Could not open repository"),
                );
              if (action === "star")
                star.mutate(!project.starred, {
                  onError: (error) =>
                    Alert.alert(
                      "Could not update project",
                      errorMessage(error),
                    ),
                });
            }}
          />
        ) : null}
      </HStack>
      {expanded ? (
        <SessionPreview
          offline={offline}
          project={project}
          onOpen={() => open(project.id)}
        />
      ) : null}
    </View>
  );
}
