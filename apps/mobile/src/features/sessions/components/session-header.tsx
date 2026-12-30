import {
  ChevronDown,
  ChevronLeft,
  EllipsisVertical,
  RotateCw,
  Search,
  Square,
  X,
  type LucideIcon,
} from "lucide-react-native";
import { Pressable, StyleSheet, TextInput, View } from "react-native";

import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { sessionState, StatusDot } from "@/shared/components/status";

import { TurnTimer } from "./session-controls";
import type { Session } from "../conversation/transcript";

export type SessionView = "chat" | "changes" | "pr";

function HeaderButton({
  icon: Icon,
  label,
  onPress,
  size = 20,
  disabled = false,
}: {
  icon: LucideIcon;
  label: string;
  onPress: () => void;
  size?: number;
  disabled?: boolean;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={label}
      disabled={disabled}
      onPress={onPress}
      className="h-11 w-11 items-center justify-center rounded-full active:bg-secondary disabled:opacity-50"
    >
      <Icon size={size} strokeWidth={1.9} color={themeColors.foreground} />
    </Pressable>
  );
}

export function SessionHeader({
  session,
  screen,
  busy,
  started,
  pending,
  reconnecting,
  cancelling,
  search,
  matchCount,
  onSearch,
  onBack,
  onSwitch,
  onReview,
  onMenu,
  onCancel,
  onReload,
}: {
  session?: Session;
  screen: SessionView;
  busy: boolean;
  started?: string;
  pending: boolean;
  reconnecting: boolean;
  cancelling: boolean;
  search: string | null;
  matchCount: number;
  onSearch: (value: string) => void;
  onBack: () => void;
  onSwitch: () => void;
  onReview: () => void;
  onMenu: () => void;
  onCancel: () => void;
  onReload: () => void;
}) {
  const chat = screen === "chat";
  const searching = chat && search !== null;
  const pr = session?.pull_request;
  const state =
    session &&
    sessionState(busy ? { ...session, lifecycle: "working" } : session);
  const attention = reconnecting || pending;
  const status = reconnecting
    ? "Reconnecting…"
    : pending
      ? "Needs approval"
      : (state?.label ?? "Loading");
  const color = attention
    ? themeColors.statusQueued
    : (state?.color ?? themeColors.mutedForeground);
  const title = session?.title || "Session";
  const showStop = busy && (pending || screen === "pr" || searching);
  return (
    <View
      className="min-h-[60px] flex-row items-center px-1 py-1.5 border-border"
      style={{ borderBottomWidth: StyleSheet.hairlineWidth }}
    >
      <HeaderButton
        icon={ChevronLeft}
        size={24}
        label={searching ? "Close search" : "Back"}
        onPress={onBack}
      />
      {searching ? (
        <View className="flex-1 flex-row items-center gap-2 pl-2 pr-1">
          <TextInput
            autoFocus
            accessibilityLabel="Search transcript"
            value={search}
            onChangeText={onSearch}
            autoCorrect={false}
            autoCapitalize="none"
            selectionColor={themeColors.primary}
            placeholder="Search messages and tools…"
            placeholderTextColor={themeColors.mutedForeground}
            className="min-h-11 flex-1 font-sans text-[16px] text-foreground"
          />
          {search.trim().length > 0 && (
            <Text
              accessibilityLiveRegion="polite"
              className="font-mono text-xs text-muted-foreground"
            >
              {matchCount}
            </Text>
          )}
          {search.length > 0 && (
            <HeaderButton
              icon={X}
              size={18}
              label="Clear search"
              onPress={() => onSearch("")}
            />
          )}
        </View>
      ) : chat ? (
        <Pressable
          accessibilityRole="button"
          accessibilityHint="Switch sessions"
          onPress={onSwitch}
          className="flex-1 min-h-11 justify-center px-1 active:opacity-70"
        >
          <View className="flex-row items-center gap-1.5">
            <Text
              numberOfLines={1}
              className="shrink font-sans-semibold text-[17px] leading-[22px] tracking-tight text-foreground"
            >
              {title}
            </Text>
            <ChevronDown
              size={15}
              strokeWidth={2}
              color={themeColors.mutedForeground}
            />
          </View>
          <View className="mt-0.5 flex-row items-center gap-1.5">
            {session?.project_name && !attention ? (
              <Text
                numberOfLines={1}
                className="shrink font-sans text-[12px] leading-4 text-muted-foreground"
                style={{ flexShrink: 3 }}
              >
                {session.project_name}
              </Text>
            ) : null}
            <StatusDot
              size={attention || state?.filled ? 6 : 4}
              color={attention || state?.filled ? color : themeColors.ring}
              filled
              pulse={reconnecting || (!pending && state?.pulse)}
            />
            <Text
              numberOfLines={1}
              className="shrink font-sans text-[12px] leading-4"
              style={{ color }}
            >
              {status}
            </Text>
            {started && !attention && <TurnTimer start={started} />}
          </View>
        </Pressable>
      ) : (
        <View className="flex-1 px-1">
          <Text
            numberOfLines={1}
            className="font-sans-semibold text-[17px] leading-[22px] tracking-tight text-foreground"
          >
            {screen === "changes" ? "Changes" : "Pull request"}
          </Text>
          <Text
            numberOfLines={1}
            className="mt-0.5 font-sans text-[12px] leading-4 text-muted-foreground"
          >
            {title}
          </Text>
        </View>
      )}
      {!searching && (screen === "changes" || (chat && pr)) && (
        <Pressable
          accessibilityRole="button"
          onPress={onReview}
          className="min-h-11 max-w-[30%] justify-center items-end px-2 active:opacity-60"
        >
          <Text
            numberOfLines={1}
            className="font-sans-medium text-[13px] text-primary"
          >
            {pr ? `PR #${pr.number}` : "Pull request"}
          </Text>
          {pr && (
            <Text
              numberOfLines={1}
              className="font-sans text-[12px] text-muted-foreground"
            >
              {pr.state}
            </Text>
          )}
        </Pressable>
      )}
      {reconnecting && (
        <HeaderButton icon={RotateCw} label="Reconnect" onPress={onReload} />
      )}
      {showStop && (
        <HeaderButton
          icon={Square}
          size={17}
          label="Stop turn"
          disabled={cancelling}
          onPress={onCancel}
        />
      )}
      {!searching && chat && (
        <HeaderButton
          icon={Search}
          label="Search transcript"
          onPress={() => onSearch("")}
        />
      )}
      {!searching && (
        <HeaderButton
          icon={EllipsisVertical}
          size={22}
          label="Session actions"
          onPress={onMenu}
        />
      )}
    </View>
  );
}
