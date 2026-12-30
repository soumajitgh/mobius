import * as Haptics from "expo-haptics";
import { ArrowUpRight, CornerDownLeft, Terminal, X } from "lucide-react-native";
import { useMemo, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, View } from "react-native";

import { BottomSheet } from "@/shared/components/bottom-sheet";
import { ListNotice } from "@/shared/components/list-layout";
import { SearchField } from "@/shared/components/search-field";
import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { EmptyState } from "@/shared/components/list-parts";

import {
  rankCommands,
  type CommandRankingContext,
  type CommandUsageStat,
  type RankedCommand,
  type SlashCommandItem,
} from "./command-ranking";

export function CommandsSheet(props: {
  isOpen: boolean;
  onClose: () => void;
  commands: readonly SlashCommandItem[];
  usage: readonly CommandUsageStat[];
  rankingContext: CommandRankingContext;
  isPending: boolean;
  error: unknown;
  /** True when the session is ready, idle, and the composer has no draft text. */
  canRunImmediately: boolean;
  hapticsEnabled: boolean;
  onRetry: () => void;
  onSelectCommand: (command: SlashCommandItem, runNow: boolean) => void;
}) {
  if (!props.isOpen) return null;
  return <CommandsSheetBody {...props} />;
}

function CommandsSheetBody({
  onClose,
  commands,
  usage,
  rankingContext,
  isPending,
  error,
  canRunImmediately,
  hapticsEnabled,
  onRetry,
  onSelectCommand,
}: {
  isOpen: boolean;
  onClose: () => void;
  commands: readonly SlashCommandItem[];
  usage: readonly CommandUsageStat[];
  rankingContext: CommandRankingContext;
  isPending: boolean;
  error: unknown;
  canRunImmediately: boolean;
  hapticsEnabled: boolean;
  onRetry: () => void;
  onSelectCommand: (command: SlashCommandItem, runNow: boolean) => void;
}) {
  const [query, setQuery] = useState("");

  const ranked = useMemo(
    () => rankCommands(commands, usage, rankingContext, query),
    [commands, usage, rankingContext, query],
  );

  const renderItem = ({ item }: { item: RankedCommand }) => {
    const { command, badge } = item;
    const expectsInput = Boolean(command.input_hint);
    const runNow = canRunImmediately && !expectsInput;

    return (
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={`Command /${command.name}${command.description ? `, ${command.description}` : ""}`}
        onPress={() => {
          if (hapticsEnabled) {
            void Haptics.selectionAsync().catch(() => undefined);
          }
          onSelectCommand(command, runNow);
          onClose();
        }}
        className="min-h-16 flex-row items-center gap-3 border-b border-border py-3 active:opacity-65"
      >
        <View className="min-w-0 flex-1 gap-1">
          <HStack className="flex-wrap items-center gap-2">
            <Text className="font-mono-semibold text-[15px] text-foreground">
              /{command.name}
            </Text>
            {command.input_hint ? (
              <Text
                numberOfLines={1}
                className="shrink rounded-md bg-secondary px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground"
              >
                {command.input_hint}
              </Text>
            ) : null}
            {badge ? (
              <View
                className={`rounded-md px-1.5 py-0.5 ${
                  badge === "Suggested" ? "bg-primary/15" : "bg-secondary"
                }`}
              >
                <Text
                  className={`font-sans-medium text-[11px] ${
                    badge === "Suggested"
                      ? "text-primary"
                      : "text-muted-foreground"
                  }`}
                >
                  {badge}
                </Text>
              </View>
            ) : null}
          </HStack>
          {command.description ? (
            <Text
              numberOfLines={2}
              className="font-sans text-[13px] leading-[18px] text-muted-foreground"
            >
              {command.description}
            </Text>
          ) : null}
        </View>
        <View className="h-9 w-9 items-center justify-center rounded-full bg-secondary">
          {runNow ? (
            <ArrowUpRight size={16} color={themeColors.primary} />
          ) : (
            <CornerDownLeft size={15} color={themeColors.mutedForeground} />
          )}
        </View>
      </Pressable>
    );
  };

  return (
    <BottomSheet close={onClose}>
      <View className="min-h-14 flex-row items-center justify-between">
        <View className="flex-1">
          <Text className="font-sans-semibold text-lg text-foreground">
            Slash commands
          </Text>
          <Text className="font-sans text-[12px] text-muted-foreground">
            Ranked by your usage and current session state
          </Text>
        </View>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Close commands"
          onPress={onClose}
          className="h-11 w-11 items-center justify-center active:opacity-60"
        >
          <X size={19} color={themeColors.foreground} />
        </Pressable>
      </View>

      <View className="pb-2.5">
        <SearchField
          value={query}
          onChangeText={setQuery}
          placeholder="Search commands (e.g. compact, review)…"
        />
      </View>

      {isPending && commands.length === 0 ? (
        <View className="items-center justify-center gap-2 py-10">
          <ActivityIndicator color={themeColors.primary} />
          <Text className="font-sans text-[13px] text-muted-foreground">
            Loading harness commands…
          </Text>
        </View>
      ) : error && commands.length === 0 ? (
        <View className="py-6">
          <EmptyState
            icon={Terminal}
            title="Couldn't load commands"
            message="The server couldn't fetch this session's slash commands."
            action={{ label: "Retry", onPress: onRetry }}
          />
        </View>
      ) : commands.length === 0 ? (
        <View className="py-8">
          <EmptyState
            icon={Terminal}
            title="No commands advertised yet"
            message="This harness has not advertised any slash commands for this session yet."
            action={{ label: "Refresh", onPress: onRetry }}
          />
        </View>
      ) : (
        <FlatList
          data={ranked}
          keyExtractor={(item) => item.command.name}
          renderItem={renderItem}
          keyboardShouldPersistTaps="handled"
          style={{ maxHeight: 420 }}
          ListEmptyComponent={
            <ListNotice
              title="No matching commands"
              message={`No command matches “${query.trim()}”.`}
              action={{ label: "Clear search", onPress: () => setQuery("") }}
            />
          }
        />
      )}
    </BottomSheet>
  );
}
