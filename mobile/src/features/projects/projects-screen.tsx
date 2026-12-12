import * as Haptics from "expo-haptics";
import * as Linking from "expo-linking";
import { useRouter } from "expo-router";
import {
  SearchX,
  CloudOff,
  Folder,
  FolderOpen,
  FolderGit2,
  EllipsisVertical,
  Activity,
  Star,
} from "lucide-react-native";
import { useQueryClient } from "@tanstack/react-query";
import React, { useCallback, useState, useEffect, useMemo } from "react";
import { Alert, Pressable, RefreshControl, FlatList, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ErrorSnackbar } from "@/components/error-snackbar";
import { OptionSheet } from "@/components/option-sheet";
import { GroupedRow, GroupHeader } from "@/components/grouped-list";
import { ListToolbar } from "@/components/list-toolbar";
import { NewSession, useOpenSession } from "./session-navigation";
import { VStack } from "@/components/ui/vstack";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

import { repositoryWebUrl, repositoryName } from "./format";
import { EmptyState, PageFooter, SkeletonRows } from "./list-parts";
import {
  filters,
  sorts,
  visibleProjects,
  type ProjectFilter,
  type ProjectSort,
} from "./project-controls";
import { SessionPreview } from "./session-preview";
import { ProjectIdentity } from "./project-identity";
import { StatusDot } from "./status";
import {
  projectKeys,
  useStarProject,
  useProjects,
  type Project,
} from "./use-projects";

function errorMessage(error: unknown): string {
  if (isApiError(error)) return error.message;
  return "Could not load projects.";
}

export function ProjectsScreen() {
  const router = useRouter();
  const openSession = useOpenSession();
  const { settings } = useSettings();
  const query = useProjects();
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
  const visibleRunning = narrowed
    ? running.filter((item) => projects.some((p) => p.id === item.project_id))
    : running;

  // The API paginates in activity order. Finish loading before declaring
  // a search empty or treating an alternative sort as complete.
  useEffect(() => {
    if (needAll && hasNextPage && !isFetching && !isError) void fetchNextPage();
  }, [needAll, hasNextPage, isFetching, isError, fetchNextPage, loaded.length]);

  function toggle(id: string) {
    if (settings.hapticsEnabled)
      void Haptics.selectionAsync().catch(() => undefined);
    const next = new Set(openIds);
    if (!next.delete(id)) next.add(id);
    setExpanded(next);
  }

  const [refreshing, setRefreshing] = useState(false);
  const [dismissedError, setDismissedError] = useState<unknown>(null);

  const onRefresh = useCallback(async () => {
    setRefreshing(true);
    try {
      await Promise.all([
        query.refetch(),
        cache.invalidateQueries({ queryKey: projectKeys.previews() }),
      ]);
    } finally {
      setRefreshing(false);
    }
  }, [query, cache]);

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
    if (!needAll && hasNextPage && !isFetching && !isError) {
      void fetchNextPage();
    }
  }, [needAll, fetchNextPage, hasNextPage, isFetching, isError]);

  const firstLoad =
    query.isPending || (needAll && hasNextPage && !isError && !projects.length);
  const failedEmpty = query.isError && projects.length === 0;
  const more = Boolean(hasNextPage);
  const error = query.error;
  const snackbar =
    error && projects.length > 0 && error !== dismissedError
      ? errorMessage(error)
      : null;

  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <ListToolbar
        title="Projects"
        placeholder="Search projects"
        search={search}
        onSearch={setSearch}
        busy={needAll && isFetchingNextPage}
        filter={{ options: filters, value: filter, change: setFilter }}
        sort={{ options: sorts, value: sort, change: setSort }}
      />
      <FlatList
        keyboardShouldPersistTaps="handled"
        keyboardDismissMode="on-drag"
        data={projects}
        keyExtractor={(p) => p.id}
        renderItem={({ item }) => (
          <ProjectRow
            project={item}
            expanded={openIds.has(item.id)}
            onToggle={() => toggle(item.id)}
            open={open}
            hapticsEnabled={settings.hapticsEnabled}
          />
        )}
        onEndReached={loadMore}
        onEndReachedThreshold={0.6}
        showsVerticalScrollIndicator={false}
        contentContainerStyle={{ paddingBottom: 104, flexGrow: 1 }}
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
          <>
            {visibleRunning.length ? (
              <>
                <GroupHeader
                  title="Running"
                  icon={
                    <Activity size={15} color={themeColors.statusBuilding} />
                  }
                />
                {visibleRunning.map((item, index) => (
                  <GroupedRow
                    key={item.id}
                    index={index}

                    separatorInset={12}
                  >
                    <Pressable
                      accessibilityRole="button"
                      accessibilityHint="Open session in dashboard"
                      onPress={() => openSession(item.project_id, item.id)}
                      className="flex-row items-center gap-2.5 py-2 active:opacity-70"
                    >
                      <VStack className="min-w-0 flex-1 gap-0.5">
                        <Text
                          numberOfLines={1}
                          className="font-sans-medium text-sm"
                        >
                          {item.title.trim() || "Untitled session"}
                        </Text>
                        <Text
                          numberOfLines={1}
                          className="text-xs text-muted-foreground"
                        >
                          {item.project_name} ·{" "}
                          {item.busy ? "Working" : "Starting"}
                        </Text>
                      </VStack>
                      <StatusDot
                        pulse
                        color={
                          item.busy
                            ? themeColors.statusBuilding
                            : themeColors.statusQueued
                        }
                      />
                    </Pressable>
                  </GroupedRow>
                ))}
                <GroupHeader
                  title={narrowed ? "Matching projects" : "All projects"}
                />
              </>
            ) : (
              <View className="h-1" />
            )}
          </>
        }
        ListEmptyComponent={
          firstLoad ? (
            <SkeletonRows count={6} />
          ) : failedEmpty ? (
            <EmptyState
              icon={CloudOff}
              title="Couldn't load projects"
              message={errorMessage(error)}
              action={{
                label: "Try again",
                onPress: () => void query.refetch(),
              }}
            />
          ) : narrowed ? (
            <EmptyState
              icon={SearchX}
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
            <EmptyState
              icon={FolderGit2}
              title="No projects yet"
              message="Create a project from the server dashboard. It will show up here with its sessions."
            />
          )
        }
        ListFooterComponent={
          projects.length > 0 ? (
            <PageFooter
              loading={isFetchingNextPage}
              hasMore={more}
              onLoadMore={() => void fetchNextPage()}
            />
          ) : undefined
        }
      />
      <NewSession />
      <ErrorSnackbar
        message={snackbar}
        onRetry={() => void query.refetch()}
        onDismiss={() => setDismissedError(error)}
      />
    </SafeAreaView>
  );
}

function ProjectRow({
  project,
  expanded,
  onToggle,
  open,
  hapticsEnabled,
}: {
  project: Project;
  expanded: boolean;
  onToggle: () => void;
  open: (id: string, active?: boolean) => void;
  hapticsEnabled: boolean;
}) {
  const [menu, setMenu] = useState(false);
  const star = useStarProject(project.id);
  const url = repositoryWebUrl(project.repository_url);
  const Icon = expanded ? FolderOpen : Folder;
  const repo = repositoryName(project.repository_url);

  const label = [
    project.name,
    project.starred ? "starred" : null,
    repo ? `repository ${repo}` : "no repository",
    project.default_branch ? `branch ${project.default_branch}` : null,
  ]
    .filter(Boolean)
    .join(", ");

  return (
    <View className="mx-4 border-b border-border py-1">
      <HStack className="items-center">
        <Pressable
          onPress={onToggle}
          accessibilityRole="button"
          accessibilityLabel={label}
          accessibilityState={{ expanded }}
          accessibilityHint={
            expanded ? "Collapse sessions" : "Preview recent sessions"
          }
          className="flex-1 flex-row items-center gap-3 py-2.5 active:opacity-70"
        >
          <Icon
            size={20}
            strokeWidth={1.7}
            color={expanded ? themeColors.primary : themeColors.mutedForeground}
          />
          <ProjectIdentity project={project} repo={repo} />
          {project.starred ? (
            <Star
              size={13}
              color={themeColors.statusQueued}
              fill={themeColors.statusQueued}
            />
          ) : null}
        </Pressable>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`Actions for ${project.name}`}
          onPress={() => setMenu(true)}
          className="-mr-2 h-11 w-11 items-center justify-center active:opacity-60"
        >
          <EllipsisVertical size={17} color={themeColors.mutedForeground} />
        </Pressable>
        {menu ? (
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
        <SessionPreview project={project} onOpen={() => open(project.id)} />
      ) : null}
    </View>
  );
}
