import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, X } from "lucide-react-native";
import { useEffect, useRef, useState } from "react";
import {
  ActivityIndicator,
  FlatList,
  Pressable,
  ScrollView,
  TextInput,
  View,
} from "react-native";
import { BottomSheet } from "@/shared/components/bottom-sheet";
import { ListNotice } from "@/shared/components/list-layout";
import { SearchField } from "@/shared/components/search-field";
import { Text } from "@/shared/ui/text";
import { useApiClient } from "@/core/providers/api-provider";
import { apiErrorFromResponse, isApiError } from "@/core/api";
import { themeColors as colors } from "@/core/theme/tokens";
import { PageFooter } from "@/shared/components/list-parts";
import { useProjectSessions, type ProjectSession } from "@/features/projects";

export type TaskTarget = Pick<
  ProjectSession,
  "id" | "title" | "project_name" | "harness"
>;

function SessionPicker({ choose }: { choose: (s: TaskTarget) => void }) {
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setQuery(search.trim()), 250);
    return () => clearTimeout(timer);
  }, [search]);
  const result = useProjectSessions("", { query });
  return (
    <>
      <View className="mb-2 flex-row">
        <SearchField
          value={search}
          onChangeText={setSearch}
          placeholder="Search sessions"
          busy={result.isFetching}
        />
      </View>
      <FlatList
        keyboardShouldPersistTaps="handled"
        data={result.sessions}
        keyExtractor={(s) => s.id}
        renderItem={({ item }) => {
          const ready =
            item.lifecycle === "live" ||
            item.lifecycle === "idle" ||
            item.lifecycle === "working";
          const available = ready && !!item.profile_id;
          return (
            <Pressable
              accessibilityRole="button"
              disabled={!available}
              onPress={() => choose(item)}
              className={`gap-1 border-b border-border py-3 active:opacity-60 ${available ? "" : "opacity-60"}`}
            >
              <Text className="font-sans-medium text-[15px]" numberOfLines={2}>
                {item.title || "New session"}
              </Text>
              <Text className="text-[13px] text-muted-foreground">
                {[
                  item.project_name,
                  item.harness,
                  !ready
                    ? item.lifecycle
                    : !item.profile_id
                      ? "Choose a model first"
                      : item.lifecycle === "working"
                        ? "Working"
                        : "",
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </Text>
            </Pressable>
          );
        }}
        ListEmptyComponent={
          result.isPending ? (
            <ActivityIndicator />
          ) : (
            <ListNotice
              title={
                result.isError
                  ? "Couldn’t load sessions"
                  : query
                    ? "No matching sessions"
                    : "Start a session in Sessions first"
              }
              action={
                result.isError
                  ? { label: "Retry", onPress: () => void result.refetch() }
                  : undefined
              }
            />
          )
        }
        ListFooterComponent={
          <PageFooter
            loading={result.isFetchingNextPage}
            hasMore={!!result.hasNextPage}
            onLoadMore={() => void result.fetchNextPage()}
          />
        }
      />
    </>
  );
}

function requestID() {
  return Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
}

export function TaskComposer({
  initial,
  initialText = "",
  close,
  queued,
}: {
  initial?: TaskTarget;
  initialText?: string;
  close: () => void;
  queued: () => void;
}) {
  const api = useApiClient();
  const cache = useQueryClient();
  const [target, setTarget] = useState(initial);
  const [choosing, setChoosing] = useState(!initial);
  const [prompt, setPrompt] = useState(initialText);
  const request = useRef({ id: "", body: "" });
  const save = useMutation({
    retry: false,
    networkMode: "always",
    mutationFn: async () => {
      const text = prompt.trim();
      if (!target || !text) return;
      const body = JSON.stringify([target.id, text]);
      if (request.current.body !== body)
        request.current = { id: requestID(), body };
      const { response, error } = await api.raw.POST("/api/v1/tasks", {
        body: {
          session_id: target.id,
          prompt: text,
          request_id: request.current.id,
        },
      });
      if (!response.ok) throw apiErrorFromResponse(response, error);
    },
    onSuccess: () => {
      void cache.invalidateQueries({ queryKey: ["tasks"] });
      queued();
    },
  });
  const disabled = save.isPending || !prompt.trim();
  const dismiss = () => {
    if (!save.isPending) close();
  };
  return (
    <BottomSheet close={dismiss}>
      <View className="min-h-16 flex-row items-center justify-between">
        <Text className="font-sans-semibold text-lg">
          {choosing ? "Choose a session" : "Queue a follow-up"}
        </Text>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Close"
          disabled={save.isPending}
          onPress={dismiss}
          className="h-12 w-12 items-center justify-center"
        >
          <X size={20} color={colors.foreground} />
        </Pressable>
      </View>
      {choosing ? (
        <SessionPicker
          choose={(s) => {
            setTarget(s);
            setChoosing(false);
            save.reset();
          }}
        />
      ) : (
        <ScrollView keyboardShouldPersistTaps="handled">
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Change session"
            disabled={save.isPending || !!initial}
            onPress={() => setChoosing(true)}
            className="mb-3 flex-row items-center gap-3 rounded-xl bg-secondary px-4 py-3"
          >
            <View className="flex-1 gap-1">
              <Text numberOfLines={2} className="font-sans-medium text-[15px]">
                {target?.title || "New session"}
              </Text>
              <Text className="text-[13px] text-muted-foreground">
                {[target?.project_name, target?.harness]
                  .filter(Boolean)
                  .join(" · ")}
              </Text>
            </View>
            {!initial && (
              <ChevronDown size={18} color={colors.mutedForeground} />
            )}
          </Pressable>
          <TextInput
            autoFocus
            multiline
            editable={!save.isPending}
            accessibilityLabel="Task instructions"
            textAlignVertical="top"
            placeholder="What should the agent do next?"
            placeholderTextColor={colors.mutedForeground}
            maxLength={4000}
            value={prompt}
            onChangeText={setPrompt}
            className="min-h-32 max-h-56 rounded-xl bg-background px-4 py-3 font-sans text-[15px] leading-6 text-foreground"
          />
          <Text className="py-3 text-[13px] leading-5 text-muted-foreground">
            Runs when the session and host are available, using this session’s
            model and approval settings.
          </Text>
          {save.isError && (
            <Text
              accessibilityLiveRegion="polite"
              className="pb-3 text-sm text-destructive"
            >
              {isApiError(save.error) && save.error.code === "task_queue_full"
                ? "Queue full. Cancel a task or wait for one to start."
                : isApiError(save.error) &&
                    save.error.code === "profile_required"
                  ? "Select a model in the session first."
                  : "Couldn’t confirm the task. Retry with the same instructions to avoid duplicates."}
            </Text>
          )}
          <Pressable
            accessibilityRole="button"
            disabled={disabled}
            onPress={() => save.mutate()}
            className={`min-h-12 items-center justify-center rounded-xl bg-primary ${disabled ? "opacity-50" : "active:opacity-80"}`}
          >
            {save.isPending ? (
              <ActivityIndicator color={colors.primaryForeground} />
            ) : (
              <Text className="font-sans-semibold text-[15px] text-primary-foreground">
                Add to queue
              </Text>
            )}
          </Pressable>
        </ScrollView>
      )}
    </BottomSheet>
  );
}
