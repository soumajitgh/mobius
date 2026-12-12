import * as Haptics from "expo-haptics";
import { useRouter } from "expo-router";
import {
  ChevronRight,
  CloudOff,
  FolderGit2,
  MessageSquare,
} from "lucide-react-native";
import React, { useCallback, useMemo, useState } from "react";
import { Pressable, RefreshControl, SectionList, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ErrorSnackbar } from "@/components/error-snackbar";
import { PageTitle } from "@/components/page-title";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

import { isRecent, relativeTime, repositoryName, spokenTime } from "./format";
import {
  EmptyState,
  PageFooter,
  RowSeparator,
  SectionHeader,
  SkeletonRows,
} from "./list-parts";
import { useProjects, type Project } from "./use-projects";

// Separators start at the text column, as in iOS plain lists.
const TEXT_INSET = 16;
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
          <ProjectRow project={item} onPress={() => open(item)} />
        )}
        renderSectionHeader={({ section }) => (
          <SectionHeader title={section.title} />
        )}
        stickySectionHeadersEnabled={false}
        ItemSeparatorComponent={() => <RowSeparator inset={TEXT_INSET} />}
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
          <VStack className="gap-1 px-4 pt-3">
            <PageTitle>projects</PageTitle>
            <Text className="font-mono text-[11px] text-muted-foreground">
              {firstLoad || failedEmpty
                ? " "
                : `${plural(projects.length, more, "project", "projects")} · ${plural(
                    sessionTotal,
                    more,
                    "session",
                    "sessions",
                  )}`}
            </Text>
          </VStack>
        }
        ListEmptyComponent={
          firstLoad ? (
            <View className="pt-5">
              <SkeletonRows count={6} inset={TEXT_INSET} />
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
              total={projects.length}
              noun={["project", "projects"]}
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
  onPress,
}: {
  project: Project;
  onPress: () => void;
}) {
  const repo = repositoryName(project.repository_url);
  const active = isRecent(project.last_activity_at, ACTIVE_WINDOW_MS);
  const when = project.last_activity_at ?? project.updated_at;
  const sessions = project.session_count;

  const label = [
    project.name,
    project.starred ? "starred" : null,
    repo ? `repository ${repo}` : "no repository",
    `${sessions} ${sessions === 1 ? "session" : "sessions"}`,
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
      className="active:bg-secondary/50"
    >
      <HStack className="items-center gap-3 px-4 py-3">
        <VStack className="min-w-0 flex-1 gap-0.5">
          <Text
            className="font-sans-medium text-[15px] text-foreground"
            numberOfLines={1}
          >
            {project.name}
          </Text>
          {repo ? (
            <Text
              className="font-mono text-[11px] text-muted-foreground"
              numberOfLines={1}
            >
              {repo}
              {project.default_branch ? (
                <Text className="text-muted-foreground/60">{`  ${project.default_branch}`}</Text>
              ) : null}
            </Text>
          ) : (
            <Text
              className="text-[11px] text-muted-foreground/60"
              numberOfLines={1}
            >
              No repository
            </Text>
          )}
        </VStack>

        <VStack className="items-end gap-1">
          <HStack className="items-center gap-1.5">
            {active ? (
              <View
                className="h-1.5 w-1.5 rounded-full"
                style={{ backgroundColor: themeColors.statusReady }}
              />
            ) : null}
            <Text
              className={`font-mono text-[11px] ${
                active ? "text-status-ready" : "text-muted-foreground"
              }`}
            >
              {active ? "active" : relativeTime(when)}
            </Text>
          </HStack>
          <HStack
            className="items-center gap-1"
            style={{ opacity: sessions > 0 ? 1 : 0.45 }}
          >
            <MessageSquare
              size={10}
              strokeWidth={2}
              color={themeColors.mutedForeground}
            />
            <Text className="font-mono text-[11px] text-muted-foreground">
              {sessions}
            </Text>
          </HStack>
        </VStack>

        <View className="-mr-1">
          <ChevronRight
            size={14}
            strokeWidth={2}
            color={themeColors.mutedForeground}
          />
        </View>
      </HStack>
    </Pressable>
  );
}
