import {
  ChevronDown,
  ChevronRight,
  FileCode,
  FileDiff,
  MessageSquarePlus,
} from "lucide-react-native";
import React, { useState } from "react";
import {
  ActivityIndicator,
  Pressable,
  RefreshControl,
  ScrollView,
  View,
} from "react-native";

import { ListNotice } from "@/components/list-layout";
import { SearchField } from "@/components/search-field";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { EmptyState } from "@/features/projects/list-parts";

import { LineCounts } from "./review-parts";
import type { SessionChangeFile, SessionChanges } from "./transcript";

function statusBadge(status: SessionChangeFile["status"]) {
  switch (status) {
    case "added":
      return { letter: "A", word: "Added", color: themeColors.statusReady };
    case "deleted":
      return { letter: "D", word: "Deleted", color: themeColors.destructive };
    case "renamed":
      return {
        letter: "R",
        word: "Renamed",
        color: themeColors.statusBuilding,
      };
    case "copied":
      return { letter: "C", word: "Copied", color: themeColors.statusBuilding };
    default:
      return { letter: "M", word: "Modified", color: themeColors.statusQueued };
  }
}

function DiffBody({ file }: { file: SessionChangeFile }) {
  const [revealed, setRevealed] = useState(!file.hidden_reason);

  if (file.binary) {
    return (
      <Text className="px-4 py-3 text-[13px] text-muted-foreground">
        Binary file changed.
      </Text>
    );
  }
  if (!revealed && file.hidden_reason) {
    return (
      <View className="items-start gap-2 px-4 py-3">
        <Text className="text-[13px] leading-5 text-muted-foreground">
          {file.hidden_reason}
        </Text>
        <Pressable
          accessibilityRole="button"
          onPress={() => setRevealed(true)}
          className="min-h-11 justify-center rounded-xl bg-secondary px-4 active:opacity-75"
        >
          <Text className="font-sans-medium text-[13px] text-foreground">
            Show diff
          </Text>
        </Pressable>
      </View>
    );
  }
  if (!file.hunks || file.hunks.length === 0) {
    return (
      <Text className="px-4 py-3 text-[13px] text-muted-foreground">
        {file.mode_change
          ? `Mode changed: ${file.mode_change}`
          : "No line changes."}
      </Text>
    );
  }
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator={false}>
      <View className="min-w-full pb-2">
        {file.hunks.map((hunk, hi) => (
          <View key={hi}>
            <View className="bg-secondary/50 px-4 py-1.5">
              <Text className="font-mono text-[12px] text-muted-foreground">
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
                  className={`flex-row pr-4 ${
                    isAdd
                      ? "bg-status-ready/12"
                      : isDel
                        ? "bg-destructive/12"
                        : ""
                  }`}
                >
                  <View
                    className={`w-1 ${
                      isAdd ? "bg-status-ready" : isDel ? "bg-destructive" : ""
                    }`}
                  />
                  <Text className="w-9 pr-2 text-right font-mono text-[12px] leading-[18px] text-muted-foreground/60">
                    {line.old_line ?? ""}
                  </Text>
                  <Text className="w-9 pr-2 text-right font-mono text-[12px] leading-[18px] text-muted-foreground/60">
                    {line.new_line ?? ""}
                  </Text>
                  <Text
                    className={`w-4 font-mono text-[12px] leading-[18px] ${
                      isAdd
                        ? "text-status-ready"
                        : isDel
                          ? "text-destructive"
                          : "text-muted-foreground"
                    }`}
                  >
                    {isAdd ? "+" : isDel ? "−" : " "}
                  </Text>
                  <Text
                    selectable
                    className="font-mono text-[12px] leading-[18px] text-foreground"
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
  );
}

function ChangeFileRow({
  file,
  initial,
  first,
  onAsk,
}: {
  file: SessionChangeFile;
  initial: boolean;
  first: boolean;
  onAsk: (path: string) => void;
}) {
  const [expanded, setExpanded] = useState(initial && !file.hidden_reason);
  const badge = statusBadge(file.status);
  const slash = file.path.lastIndexOf("/");
  const name = file.path.slice(slash + 1);
  const dir = slash >= 0 ? file.path.slice(0, slash) : "";
  const Chevron = expanded ? ChevronDown : ChevronRight;

  return (
    <View>
      {!first ? <View className="h-px bg-border" /> : null}
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={`${badge.word} ${file.path}, ${file.additions} added, ${file.deletions} removed`}
        accessibilityState={{ expanded }}
        onPress={() => setExpanded((v) => !v)}
        className="min-h-16 flex-row items-center gap-3 px-4 py-3 active:opacity-60"
      >
        <Chevron size={16} color={themeColors.mutedForeground} />
        <View
          className="h-6 w-6 items-center justify-center rounded-md"
          style={{ backgroundColor: `${badge.color}22` }}
        >
          <Text
            className="font-mono-semibold text-[12px]"
            style={{ color: badge.color }}
          >
            {badge.letter}
          </Text>
        </View>
        <View className="flex-1 gap-0.5">
          <Text
            numberOfLines={1}
            className="font-mono-medium text-[14px] leading-5 text-foreground"
          >
            {name}
          </Text>
          {dir ? (
            <Text
              numberOfLines={1}
              ellipsizeMode="middle"
              className="font-mono text-[13px] leading-5 text-muted-foreground"
            >
              {dir}
            </Text>
          ) : null}
          {file.old_path ? (
            <Text
              numberOfLines={1}
              ellipsizeMode="middle"
              className="font-mono text-[13px] leading-5 text-muted-foreground"
            >
              from {file.old_path}
            </Text>
          ) : null}
        </View>
        <LineCounts additions={file.additions} deletions={file.deletions} />
      </Pressable>

      {expanded ? (
        <View>
          {dir || file.old_path ? (
            <Text
              selectable
              className="px-4 pb-2 font-mono text-[12px] leading-[18px] text-muted-foreground"
            >
              {file.path}
            </Text>
          ) : null}
          <DiffBody file={file} />
          <Pressable
            accessibilityRole="button"
            accessibilityLabel={`Ask about ${file.path}`}
            onPress={() => onAsk(file.path)}
            className="mx-4 mb-2 min-h-11 flex-row items-center gap-2 self-start active:opacity-60"
          >
            <MessageSquarePlus size={16} color={themeColors.primary} />
            <Text className="font-sans-medium text-[13px] text-primary">
              Ask about this file
            </Text>
          </Pressable>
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
      <View
        accessibilityLiveRegion="polite"
        className="flex-1 items-center justify-center gap-2"
      >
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
      keyboardDismissMode="on-drag"
      contentContainerStyle={{ paddingBottom: 32 }}
      refreshControl={
        <RefreshControl
          refreshing={isRefetching}
          onRefresh={onRefresh}
          tintColor={themeColors.primary}
        />
      }
    >
      {error ? (
        <ListNotice
          inline
          title="Showing the last loaded diff"
          message="The latest changes couldn't be loaded."
          action={{ label: "Retry", onPress: onRefresh }}
        />
      ) : null}

      {changes ? (
        <View className="min-h-16 flex-row items-center gap-3 px-4 py-3">
          <View className="flex-1 gap-0.5">
            <Text className="font-sans-medium text-[15px] leading-5 text-foreground">
              {changes.file_count} {changes.file_count === 1 ? "file" : "files"}{" "}
              changed
            </Text>
            <Text
              numberOfLines={1}
              className="text-[13px] leading-5 text-muted-foreground"
            >
              Compared with{" "}
              <Text className="font-mono text-[13px] text-muted-foreground">
                {changes.base || "an empty tree"}
              </Text>
            </Text>
          </View>
          <LineCounts
            additions={changes.additions}
            deletions={changes.deletions}
          />
        </View>
      ) : null}

      {files.length > 1 ? (
        <View className="flex-row px-4 pb-2">
          <SearchField
            value={filter}
            onChangeText={setFilter}
            placeholder="Filter files by path"
          />
        </View>
      ) : null}

      {changes?.truncated ? (
        <Text className="px-4 pb-2 text-[13px] leading-5 text-status-queued">
          Some large files were left out to keep the diff fast on mobile.
        </Text>
      ) : null}

      <View className="h-px bg-border" />

      {files.length === 0 ? (
        <View className="py-12">
          <EmptyState
            icon={FileDiff}
            title="No changes yet"
            message="Edits made in this session's sandbox will appear here."
          />
        </View>
      ) : visible.length === 0 ? (
        <ListNotice
          title="No matching files"
          message={`No changed path contains “${filter.trim()}”.`}
          action={{ label: "Clear filter", onPress: () => setFilter("") }}
        />
      ) : (
        visible.map((file, index) => (
          <ChangeFileRow
            key={file.path}
            file={file}
            first={index === 0}
            initial={index === 0}
            onAsk={onAsk}
          />
        ))
      )}
    </ScrollView>
  );
}
