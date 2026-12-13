import {
  ChevronDown,
  ChevronRight,
  FileCode,
  FileDiff,
  GitBranch,
  MessageSquarePlus,
} from "lucide-react-native";
import React, { useState } from "react";
import {
  ActivityIndicator,
  Pressable,
  RefreshControl,
  ScrollView,
  TextInput,
  View,
} from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { EmptyState } from "@/features/projects/list-parts";

import type { SessionChangeFile, SessionChanges } from "./transcript";

function statusBadge(status: SessionChangeFile["status"]) {
  switch (status) {
    case "added":
      return { letter: "A", color: themeColors.statusReady };
    case "deleted":
      return { letter: "D", color: themeColors.destructive };
    case "renamed":
      return { letter: "R", color: themeColors.statusBuilding };
    case "copied":
      return { letter: "C", color: themeColors.statusBuilding };
    default:
      return { letter: "M", color: themeColors.statusQueued };
  }
}

function ChangeFileCard({
  file,
  initial,
  onAsk,
}: {
  file: SessionChangeFile;
  initial: boolean;
  onAsk: (path: string) => void;
}) {
  const [expanded, setExpanded] = useState(initial && !file.hidden_reason);
  const [revealed, setRevealed] = useState(!file.hidden_reason);
  const badge = statusBadge(file.status);

  return (
    <View className="overflow-hidden rounded-xl border border-border bg-card">
      <Pressable
        accessibilityRole="button"
        onPress={() => setExpanded((v) => !v)}
        className="min-h-12 flex-row items-center gap-2.5 px-3 py-2.5 active:opacity-75"
      >
        {expanded ? (
          <ChevronDown size={15} color={themeColors.mutedForeground} />
        ) : (
          <ChevronRight size={15} color={themeColors.mutedForeground} />
        )}
        <View
          className="h-5 w-5 items-center justify-center rounded"
          style={{ backgroundColor: `${badge.color}22` }}
        >
          <Text
            className="font-mono-semibold text-[11px]"
            style={{ color: badge.color }}
          >
            {badge.letter}
          </Text>
        </View>
        <View className="flex-1">
          <Text
            numberOfLines={1}
            className="font-mono text-[12px] text-foreground"
          >
            {file.path.split("/").pop()}
          </Text>
          {file.path.includes("/") && (
            <Text
              numberOfLines={1}
              ellipsizeMode="middle"
              className="font-mono text-[11px] text-muted-foreground"
            >
              {file.path.slice(0, file.path.lastIndexOf("/"))}
            </Text>
          )}
          {file.old_path ? (
            <Text
              numberOfLines={1}
              className="font-mono text-[11px] text-muted-foreground"
            >
              from {file.old_path}
            </Text>
          ) : null}
        </View>
        <HStack className="items-center gap-1.5">
          {file.additions > 0 ? (
            <Text className="font-mono text-[11px] text-status-ready">
              +{file.additions}
            </Text>
          ) : null}
          {file.deletions > 0 ? (
            <Text className="font-mono text-[11px] text-destructive">
              -{file.deletions}
            </Text>
          ) : null}
        </HStack>
      </Pressable>

      {expanded ? (
        <View className="border-t border-border bg-background">
          <Pressable
            accessibilityRole="button"
            onPress={() => onAsk(file.path)}
            className="min-h-11 flex-row items-center gap-2 px-3"
          >
            <MessageSquarePlus size={15} color={themeColors.primary} />
            <Text className="font-sans-medium text-[13px] text-primary">
              Ask about this file
            </Text>
          </Pressable>
          {file.binary ? (
            <Text className="px-3 py-3 font-mono text-[12px] text-muted-foreground">
              Binary file changed.
            </Text>
          ) : !revealed && file.hidden_reason ? (
            <View className="items-start gap-2 px-3 py-3">
              <Text className="font-sans text-[12px] text-muted-foreground">
                {file.hidden_reason}
              </Text>
              <Pressable
                accessibilityRole="button"
                onPress={() => setRevealed(true)}
                className="rounded-lg border border-border bg-secondary px-3 py-1.5 active:opacity-75"
              >
                <Text className="font-sans-medium text-[12px] text-foreground">
                  Show diff
                </Text>
              </Pressable>
            </View>
          ) : file.hunks && file.hunks.length > 0 ? (
            <ScrollView horizontal showsHorizontalScrollIndicator={false}>
              <View className="min-w-full py-1.5">
                {file.hunks.map((hunk, hi) => (
                  <View key={hi}>
                    <View className="bg-card/80 px-3 py-1">
                      <Text className="font-mono text-[11px] text-status-building">
                        {hunk.header}
                        {hunk.section ? ` ${hunk.section}` : ""}
                      </Text>
                    </View>
                    {hunk.lines.map((line, li) => {
                      // Some servers return gitdiff names instead of OpenAPI symbols.
                      const op: string = line.op;
                      const isAdd = op === "+" || op === "add";
                      const isDel = op === "-" || op === "remove";
                      return (
                        <View
                          key={li}
                          className={`flex-row px-2.5 py-0.5 ${
                            isAdd
                              ? "bg-status-ready/12"
                              : isDel
                                ? "bg-destructive/12"
                                : ""
                          }`}
                        >
                          <Text className="w-8 pr-2 text-right font-mono text-[11px] text-muted-foreground/60">
                            {line.old_line ?? ""}
                          </Text>
                          <Text className="w-8 pr-2 text-right font-mono text-[11px] text-muted-foreground/60">
                            {line.new_line ?? ""}
                          </Text>
                          <Text
                            className={`w-4 font-mono text-[11px] ${
                              isAdd
                                ? "text-status-ready"
                                : isDel
                                  ? "text-destructive"
                                  : "text-muted-foreground"
                            }`}
                          >
                            {isAdd ? "+" : isDel ? "-" : " "}
                          </Text>
                          <Text
                            selectable
                            className={`font-mono text-[11px] leading-[17px] ${
                              isAdd
                                ? "text-status-ready"
                                : isDel
                                  ? "text-destructive"
                                  : "text-foreground"
                            }`}
                          >
                            {line.text}
                          </Text>
                        </View>
                      );
                    })}
                  </View>
                ))}
              </View>
            </ScrollView>
          ) : (
            <Text className="px-3 py-3 font-mono text-[12px] text-muted-foreground">
              {file.mode_change
                ? `Mode changed: ${file.mode_change}`
                : "No line changes."}
            </Text>
          )}
        </View>
      ) : null}
    </View>
  );
}

export function ChangesTab({
  changes,
  isPending,
  isRefetching,
  error,
  notReady,
  onRefresh,
  onAsk,
}: {
  changes?: SessionChanges;
  isPending: boolean;
  isRefetching: boolean;
  error: unknown;
  notReady: boolean;
  onRefresh: () => void;
  onAsk: (path: string) => void;
}) {
  const [filter, setFilter] = useState("");
  if (notReady) {
    return (
      <View className="flex-1 justify-center px-6">
        <EmptyState
          icon={FileDiff}
          title="Session not ready"
          message="Start the session to inspect workspace changes."
        />
      </View>
    );
  }

  if (isPending && !changes) {
    return (
      <View className="flex-1 items-center justify-center gap-2">
        <ActivityIndicator color={themeColors.primary} />
        <Text className="font-sans text-[13px] text-muted-foreground">
          Reading workspace diff…
        </Text>
      </View>
    );
  }

  if (error && !changes) {
    return (
      <View className="flex-1 justify-center px-6">
        <EmptyState
          icon={FileCode}
          title="Couldn't load changes"
          message="Git could not read the session workspace right now."
          action={{ label: "Retry", onPress: onRefresh }}
        />
      </View>
    );
  }

  const files = changes?.files ?? [];
  const query = filter.trim().toLowerCase();
  const visible = files.filter(
    (file) =>
      file.path.toLowerCase().includes(query) ||
      file.old_path?.toLowerCase().includes(query),
  );

  return (
    <ScrollView
      className="flex-1"
      keyboardShouldPersistTaps="handled"
      contentContainerStyle={{ padding: 14, gap: 10, paddingBottom: 32 }}
      refreshControl={
        <RefreshControl
          refreshing={isRefetching}
          onRefresh={onRefresh}
          tintColor={themeColors.primary}
        />
      }
    >
      {changes ? (
        <HStack className="items-center justify-between rounded-xl border border-border bg-card px-3.5 py-2.5">
          <HStack className="flex-1 items-center gap-2">
            <GitBranch size={14} color={themeColors.mutedForeground} />
            <Text
              numberOfLines={1}
              className="shrink font-mono text-[12px] text-muted-foreground"
            >
              vs {changes.base || "empty"}
            </Text>
          </HStack>
          <HStack className="items-center gap-2.5">
            <Text className="font-mono text-[12px] text-foreground">
              {changes.file_count} {changes.file_count === 1 ? "file" : "files"}
            </Text>
            <Text className="font-mono text-[12px] text-status-ready">
              +{changes.additions}
            </Text>
            <Text className="font-mono text-[12px] text-destructive">
              -{changes.deletions}
            </Text>
          </HStack>
        </HStack>
      ) : null}

      {files.length > 1 && (
        <TextInput
          value={filter}
          onChangeText={setFilter}
          accessibilityLabel="Filter files"
          placeholder="Filter files by path…"
          autoCorrect={false}
          autoCapitalize="none"
          clearButtonMode="while-editing"
          placeholderTextColor={themeColors.mutedForeground}
          className="min-h-11 px-3 rounded-xl border border-border text-foreground"
        />
      )}
      {changes?.truncated ? (
        <Text className="px-1 font-sans text-[12px] text-status-queued">
          Some large files were omitted to keep the diff fast on mobile.
        </Text>
      ) : null}

      {files.length === 0 ? (
        <View className="py-12">
          <EmptyState
            icon={FileDiff}
            title="No changes yet"
            message="Edits made in this session's sandbox will appear here."
          />
        </View>
      ) : visible.length === 0 ? (
        <Text className="text-muted-foreground">No matching files</Text>
      ) : (
        visible.map((file, index) => (
          <ChangeFileCard
            key={file.path}
            file={file}
            initial={index === 0}
            onAsk={onAsk}
          />
        ))
      )}
    </ScrollView>
  );
}
