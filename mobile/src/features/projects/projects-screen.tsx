import * as Haptics from "expo-haptics";
import { useRouter } from "expo-router";
import {
  ChevronRight,
  CloudOff,
  FolderGit2,
  History,
  MessageSquare,
  Star,
} from "lucide-react-native";
import React, { useCallback, useMemo, useState } from "react";
import { Pressable, RefreshControl, SectionList, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ErrorSnackbar } from "@/components/error-snackbar";
import { GroupHeader } from "@/components/grouped-list";
import { PageTitle } from "@/components/page-title";
import { Card } from "@/components/ui/card";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

import { isRecent, relativeTime, repositoryName, spokenTime } from "./format";
import { EmptyState, PageFooter, SkeletonRows } from "./list-parts";
import { ProjectIdentity } from "./project-identity";
import { useProjects, type Project } from "./use-projects";

// A project whose sessions changed this recently reads as active.
const ACTIVE_WINDOW_MS = 10 * 60_000;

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
  const { projects, fetchNextPage, hasNextPage, isFetchingNextPage } = query;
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
    (project: Project) => {
      if (settings.hapticsEnabled) {
        void Haptics.selectionAsync().catch(() => undefined);
      }
      router.push({
        pathname: "/projects/[projectId]",
        params: { projectId: project.id },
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

  // The server lists starred projects first, so splitting keeps both
  // sections in server order across pages.
  const sections = useMemo(() => {
    const starred = projects.filter((p) => p.starred);
    const rest = projects.filter((p) => !p.starred);
    return [
      { key: "starred", title: "Starred", data: starred },
      { key: "recent", title: "Recently active", data: rest },
    ].filter((s) => s.data.length > 0);
  }, [projects]);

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
      <SectionList
        sections={sections}
        keyExtractor={(p) => p.id}
        renderItem={({ item }) => (
          <ProjectCard project={item} onPress={() => open(item)} />
        )}
        ItemSeparatorComponent={CardGap}
        renderSectionHeader={({ section }) => (
          <GroupHeader
            title={section.title}
            icon={
              section.key === "starred" ? (
                <Star
                  size={15}
                  color={themeColors.statusQueued}
                  fill={themeColors.statusQueued}
                />
              ) : (
                <History size={16} color={themeColors.mutedForeground} />
              )
            }
          />
        )}
        stickySectionHeadersEnabled={false}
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
        }
        ListEmptyComponent={
          firstLoad ? (
            <View className="pt-10">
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

function CardGap() {
  return <View className="h-2" />;
}

function ProjectCard({
  project,
  onPress,
}: {
  project: Project;
  onPress: () => void;
}) {
  const repo = repositoryName(project.repository_url);
  const active = isRecent(project.last_activity_at, ACTIVE_WINDOW_MS);
  const when = project.last_activity_at ?? project.updated_at;
  const label = [
    project.name,
    project.starred ? "starred" : null,
    repo ? `repository ${repo}` : "no repository",
    project.default_branch ? `branch ${project.default_branch}` : null,
    plural(project.session_count, false, "session", "sessions"),
    active ? "active now" : `updated ${spokenTime(when)}`,
  ]
    .filter(Boolean)
    .join(", ");

  return (
    <Pressable
      onPress={onPress}
      accessibilityRole="button"
      accessibilityLabel={label}
      accessibilityHint="Opens the project and its sessions"
      className="mx-4 active:opacity-70"
    >
      <Card size="sm" className="flex-row items-center gap-2.5 py-2.5">
        <ProjectIdentity project={project} repo={repo} />
        <HStack className="min-w-8 items-center gap-1">
          <MessageSquare size={13} color={themeColors.mutedForeground} />
          <Text className="font-mono text-xs text-muted-foreground">
            {project.session_count}
          </Text>
        </HStack>
        <HStack className="min-w-9 items-center justify-end gap-1">
          {active ? (
            <View className="h-1.5 w-1.5 rounded-full bg-status-ready" />
          ) : null}
          <Text
            className={`text-xs tabular-nums ${active ? "text-status-ready" : "text-muted-foreground"}`}
          >
            {active ? "Active" : relativeTime(when)}
          </Text>
        </HStack>
        <ChevronRight size={15} color={themeColors.mutedForeground} />
      </Card>
    </Pressable>
  );
}
