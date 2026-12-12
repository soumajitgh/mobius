import * as Haptics from "expo-haptics";
import * as Linking from "expo-linking";
import { useRouter } from "expo-router";
import {
  ChevronRight,
  CloudOff,
  FolderGit2,
  EllipsisVertical,
  Activity,
  MessageSquare,
  Star,
} from "lucide-react-native";
import React, { useCallback, useState } from "react";
import { Alert, Pressable, RefreshControl, FlatList, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ErrorSnackbar } from "@/components/error-snackbar";
import { OptionSheet } from "@/components/option-sheet";
import { GroupedRow, GroupHeader } from "@/components/grouped-list";
import { PageTitle } from "@/components/page-title";
import { VStack } from "@/components/ui/vstack";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

import {
  repositoryWebUrl,
  relativeTime,
  repositoryName,
  spokenTime,
} from "./format";
import { EmptyState, PageFooter, SkeletonRows } from "./list-parts";
import { ProjectIdentity } from "./project-identity";
import { StatusDot } from "./status";
import { useStarProject, useProjects, type Project } from "./use-projects";

function errorMessage(error: unknown): string {
  if (isApiError(error)) return error.message;
  return "Could not load projects.";
}

function plural(n: number, more: boolean, one: string, many: string) {
  return `${n}${more ? "+" : ""} ${n === 1 && !more ? one : many}`;
}

export function ProjectsScreen() {
  const router = useRouter();
  const { settings } = useSettings();
  const query = useProjects();
  const { projects, running, fetchNextPage, hasNextPage, isFetchingNextPage } =
    query;
  const [refreshing, setRefreshing] = useState(false);
  const [dismissedError, setDismissedError] = useState<unknown>(null);

  const onRefresh = useCallback(async () => {
    setRefreshing(true);
    try {
      await query.refetch();
    } finally {
      setRefreshing(false);
    }
  }, [query]);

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
    if (hasNextPage && !isFetchingNextPage && !query.isFetchNextPageError) {
      void fetchNextPage();
    }
  }, [
    fetchNextPage,
    hasNextPage,
    isFetchingNextPage,
    query.isFetchNextPageError,
  ]);

  const firstLoad = query.isPending;
  const failedEmpty = query.isError && projects.length === 0;
  const sessionTotal = projects.reduce((sum, p) => sum + p.session_count, 0);
  const more = Boolean(hasNextPage);
  const error = query.error;
  const snackbar =
    error && projects.length > 0 && error !== dismissedError
      ? errorMessage(error)
      : null;

  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <FlatList
        data={projects}
        keyExtractor={(p) => p.id}
        renderItem={({ item, index }) => (
          <GroupedRow index={index} count={projects.length} separatorInset={12}>
            <ProjectRow
              project={item}
              open={open}
              hapticsEnabled={settings.hapticsEnabled}
            />
          </GroupedRow>
        )}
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
          <>
            <HStack className="flex-wrap items-baseline justify-between gap-x-3 gap-y-1 px-4 pt-3">
              <PageTitle>projects</PageTitle>
              <Text className="text-xs text-muted-foreground">
                {firstLoad || failedEmpty
                  ? " "
                  : `${plural(projects.length, more, "project", "projects")} · ${plural(
                      sessionTotal,
                      more,
                      "session",
                      "sessions",
                    )}`}
              </Text>
            </HStack>
            {running.length ? (
              <>
                <GroupHeader
                  title="Running"
                  icon={
                    <Activity size={15} color={themeColors.statusBuilding} />
                  }
                />
                {running.map((item, index) => (
                  <GroupedRow
                    key={item.id}
                    index={index}
                    count={running.length}
                    separatorInset={30}
                  >
                    <Pressable
                      accessibilityRole="button"
                      accessibilityHint="Open active sessions"
                      onPress={() => open(item.project_id, true)}
                      className="flex-row items-center gap-2.5 px-3 py-2 active:opacity-70"
                    >
                      <StatusDot
                        pulse
                        color={
                          item.busy
                            ? themeColors.statusBuilding
                            : themeColors.statusQueued
                        }
                      />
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
                      <Text className="text-xs text-muted-foreground">
                        {relativeTime(item.updated_at)}
                      </Text>
                      <ChevronRight
                        size={15}
                        color={themeColors.mutedForeground}
                      />
                    </Pressable>
                  </GroupedRow>
                ))}
                <GroupHeader title="All projects" />
              </>
            ) : (
              <View className="h-4" />
            )}
          </>
        }
        ListEmptyComponent={
          firstLoad ? (
            <View className="pt-0">
              <SkeletonRows count={6} />
            </View>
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
  open,
  hapticsEnabled,
}: {
  project: Project;
  open: (id: string, active?: boolean) => void;
  hapticsEnabled: boolean;
}) {
  const [menu, setMenu] = useState(false);
  const star = useStarProject(project.id);
  const url = repositoryWebUrl(project.repository_url);
  const repo = repositoryName(project.repository_url);

  const when = project.last_activity_at ?? project.updated_at;
  const label = [
    project.name,
    project.starred ? "starred" : null,
    repo ? `repository ${repo}` : "no repository",
    project.default_branch ? `branch ${project.default_branch}` : null,
    plural(project.session_count, false, "session", "sessions"),
    `updated ${spokenTime(when)}`,
  ]
    .filter(Boolean)
    .join(", ");

  return (
    <HStack className="items-center">
      <Pressable
        onPress={() => open(project.id)}
        accessibilityRole="button"
        accessibilityLabel={label}
        accessibilityHint="Opens the project and its sessions"
        className="flex-1 flex-row items-center gap-2.5 pl-3 py-2.5 active:opacity-70"
      >
        {project.starred ? (
          <Star
            size={13}
            color={themeColors.statusQueued}
            fill={themeColors.statusQueued}
          />
        ) : null}
        <ProjectIdentity project={project} repo={repo} />
        <HStack className="min-w-8 items-center gap-1">
          <MessageSquare size={13} color={themeColors.mutedForeground} />
          <Text className="font-mono text-xs text-muted-foreground">
            {project.session_count}
          </Text>
        </HStack>
        <Text className="min-w-9 text-right text-xs tabular-nums text-muted-foreground">
          {relativeTime(when)}
        </Text>
      </Pressable>
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={`Actions for ${project.name}`}
        onPress={() => setMenu(true)}
        className="h-11 w-11 items-center justify-center active:opacity-60"
      >
        <EllipsisVertical size={17} color={themeColors.mutedForeground} />
      </Pressable>
      {menu ? (
        <OptionSheet<"active" | "star" | "repo">
          isOpen
          onClose={() => setMenu(false)}
          title={project.name}
          hapticsEnabled={hapticsEnabled}
          options={[
            { id: "active", label: "Active sessions" },
            {
              id: "star",
              label: project.starred ? "Unstar project" : "Star project",
            },
            ...(url ? [{ id: "repo" as const, label: "Open repository" }] : []),
          ]}
          onChange={(action) => {
            if (action === "active") open(project.id, true);
            if (action === "repo" && url)
              void Linking.openURL(url).catch(() =>
                Alert.alert("Could not open repository"),
              );
            if (action === "star")
              star.mutate(!project.starred, {
                onError: (error) =>
                  Alert.alert("Could not update project", errorMessage(error)),
              });
          }}
        />
      ) : null}
    </HStack>
  );
}
