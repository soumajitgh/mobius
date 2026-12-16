import { type LucideIcon } from "lucide-react-native";
import { ActivityIndicator, Pressable, ScrollView } from "react-native";

import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";

import type { RankedCommand } from "./command-ranking";
import type { SessionCommand } from "../conversation/transcript";

export function AddTile({
  icon: Icon,
  label,
  accessibilityLabel,
  accent,
  disabled,
  onPress,
}: {
  icon: LucideIcon;
  label: string;
  accessibilityLabel: string;
  accent?: boolean;
  disabled?: boolean;
  onPress: () => void;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={accessibilityLabel}
      accessibilityState={{ disabled: Boolean(disabled) }}
      disabled={disabled}
      onPress={onPress}
      className={`min-h-20 flex-1 items-center justify-center gap-2 rounded-2xl bg-secondary px-1 py-3 active:opacity-65 ${
        disabled ? "opacity-40" : ""
      }`}
    >
      <Icon
        size={21}
        color={accent ? themeColors.primary : themeColors.foreground}
      />
      <Text
        numberOfLines={1}
        className="font-sans-medium text-[13px] text-foreground"
      >
        {label}
      </Text>
    </Pressable>
  );
}

const SUGGESTION_ROW_HEIGHT = 44;
const MAX_VISIBLE_SUGGESTIONS = 5;

export function CommandSuggestions({
  query,
  suggestions,
  loading,
  failed,
  available,
  onSelect,
}: {
  query: string;
  suggestions: readonly RankedCommand[];
  loading: boolean;
  failed: boolean;
  available: boolean;
  onSelect: (command: SessionCommand) => void;
}) {
  if (suggestions.length === 0) {
    const notice = loading
      ? "Loading commands…"
      : failed && !available
        ? "Couldn't load commands. Retry from + › Commands."
        : !available
          ? "This harness has not advertised any commands yet."
          : `No command matches “/${query}”.`;
    return (
      <HStack className="min-h-11 items-center gap-2 border-b border-border px-2.5">
        {loading ? (
          <ActivityIndicator size="small" color={themeColors.mutedForeground} />
        ) : null}
        <Text className="flex-1 font-sans text-[13px] text-muted-foreground">
          {notice}
        </Text>
      </HStack>
    );
  }

  return (
    <ScrollView
      keyboardShouldPersistTaps="always"
      accessibilityLabel="Matching commands"
      className="border-b border-border"
      style={{
        maxHeight: SUGGESTION_ROW_HEIGHT * MAX_VISIBLE_SUGGESTIONS + 4,
        flexGrow: 0,
      }}
      contentContainerStyle={{ paddingVertical: 2 }}
    >
      {suggestions.map(({ command, badge }) => (
        <Pressable
          key={command.name}
          accessibilityRole="button"
          accessibilityLabel={`/${command.name}${command.description ? `, ${command.description}` : ""}`}
          onPress={() => onSelect(command)}
          className="flex-row items-center gap-2 rounded-lg px-2.5 active:bg-secondary"
          style={{ minHeight: SUGGESTION_ROW_HEIGHT }}
        >
          <Text
            numberOfLines={1}
            className="max-w-[55%] font-mono-medium text-[14px] text-foreground"
          >
            /{command.name}
          </Text>
          {command.input_hint ? (
            <Text
              numberOfLines={1}
              className="max-w-[30%] shrink font-mono text-[11px] text-muted-foreground"
            >
              {command.input_hint}
            </Text>
          ) : null}
          <Text
            numberOfLines={1}
            className="flex-1 font-sans text-[13px] text-muted-foreground"
          >
            {command.description ?? ""}
          </Text>
          {badge === "Suggested" ? (
            <Text className="font-sans-medium text-[11px] text-primary">
              Suggested
            </Text>
          ) : null}
        </Pressable>
      ))}
    </ScrollView>
  );
}
