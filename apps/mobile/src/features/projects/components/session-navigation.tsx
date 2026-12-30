import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "expo-router";
import { Folder, SquarePen, X } from "lucide-react-native";
import { useState } from "react";
import {
  ActivityIndicator,
  Alert,
  FlatList,
  Pressable,
  View,
} from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { useApiClient } from "@/core/providers/api-provider";
import { isApiError } from "@/core/api";
import { BottomSheet } from "@/shared/components/bottom-sheet";
import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { projectKeys, useProjects, type Project } from "../hooks/use-projects";
import { EmptyState, PageFooter } from "@/shared/components/list-parts";
import { ProjectIdentity } from "./project-identity";
import { repositoryName } from "../lib/format";

export function useOpenSession() {
  const router = useRouter();
  return (_project: string, id: string) => {
    router.push({
      pathname: "/sessions/[sessionId]",
      params: { sessionId: id },
    });
  };
}

function ChooseProject({
  close,
  choose,
}: {
  close: () => void;
  choose: (project: Project) => void;
}) {
  const query = useProjects();
  return (
    <BottomSheet close={close}>
      <View className="min-h-16 flex-row items-center justify-between">
        <Text className="font-sans-semibold text-lg">New session</Text>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Cancel"
          className="h-11 w-11 items-center justify-center"
          onPress={close}
        >
          <X size={19} color={themeColors.foreground} />
        </Pressable>
      </View>
      <Text className="pb-3 text-sm text-muted-foreground">
        Choose a project to start a new coding session.
      </Text>
      <FlatList
        data={query.projects}
        keyExtractor={(p) => p.id}
        renderItem={({ item }) => (
          <Pressable
            accessibilityRole="button"
            onPress={() => choose(item)}
            className="min-h-14 flex-row items-center gap-3 border-t border-border py-2 active:opacity-60"
          >
            <Folder size={18} color={themeColors.primary} />
            <ProjectIdentity
              project={item}
              repo={repositoryName(item.repository_url)}
            />
          </Pressable>
        )}
        ListEmptyComponent={
          query.isPending ? (
            <ActivityIndicator />
          ) : (
            <EmptyState
              icon={Folder}
              title={
                query.isError
                  ? "Couldn't load projects"
                  : "Create a project on your server first"
              }
              action={
                query.isError
                  ? { label: "Retry", onPress: () => void query.refetch() }
                  : undefined
              }
            />
          )
        }
        ListFooterComponent={
          <PageFooter
            loading={query.isFetchingNextPage}
            hasMore={!!query.hasNextPage}
            onLoadMore={() => void query.fetchNextPage()}
          />
        }
      />
    </BottomSheet>
  );
}
export function NewSession({
  project,
  extended = false,
}: {
  project?: Project;
  extended?: boolean;
}) {
  const [picker, setPicker] = useState(false);
  const open = useOpenSession();
  const api = useApiClient();
  const cache = useQueryClient();
  const insets = useSafeAreaInsets();
  const create = useMutation({
    retry: false,
    mutationFn: (projectId: string) =>
      api.sessions.create({ project_id: projectId }),
    onSuccess: (item) => {
      void cache.invalidateQueries({ queryKey: projectKeys.all });
      open(item.project_id, item.id);
    },
    onError: (error) =>
      Alert.alert(
        "Couldn't start session",
        isApiError(error) && error.status === 409
          ? "Connect a compatible API key provider in your dashboard first."
          : isApiError(error)
            ? error.message
            : "Check the session list before trying again.",
      ),
  });
  function start(p: Project) {
    setPicker(false);
    create.mutate(p.id);
  }
  return (
    <>
      <Pressable
        accessibilityRole="button"
        accessibilityLabel="New session"
        disabled={create.isPending}
        onPress={() =>
          project
            ? Alert.alert(
                "New session",
                `Start a session in ${project.name}?`,
                [
                  { text: "Cancel", style: "cancel" },
                  { text: "Start", onPress: () => start(project) },
                ],
              )
            : setPicker(true)
        }
        className={`absolute right-5 h-14 flex-row items-center justify-center rounded-full bg-primary active:opacity-80 ${extended ? "gap-2 px-5" : "w-14"}`}
        style={{ bottom: 20 + (project ? insets.bottom : 0), elevation: 5 }}
      >
        {create.isPending ? (
          <ActivityIndicator color={themeColors.primaryForeground} />
        ) : (
          <SquarePen
            size={22}
            strokeWidth={2}
            color={themeColors.primaryForeground}
          />
        )}
        {extended && (
          <Text className="font-sans-medium text-sm text-primary-foreground">
            New session
          </Text>
        )}
      </Pressable>
      {picker ? (
        <ChooseProject close={() => setPicker(false)} choose={start} />
      ) : null}
    </>
  );
}
