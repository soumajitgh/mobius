import * as Haptics from "expo-haptics";
import {
  ArrowUpDown,
  Check,
  Search,
  X,
  type LucideIcon,
} from "lucide-react-native";
import React, { useState } from "react";
import {
  ActivityIndicator,
  Modal,
  Pressable,
  TextInput,
  View,
} from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Skeleton } from "@/components/ui/skeleton";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { fontFamilies, themeColors } from "@/core/theme/tokens";

/* Plain-list building blocks, after the iOS plain list style: full-bleed
   rows, hairline separators inset to the text column, small uppercase
   section headers. No cards. */

/** Hairline separator inset to line up with a row's text column. */
export function RowSeparator({ inset }: { inset: number }) {
  return (
    <View style={{ marginLeft: inset, height: 0.5 }} className="bg-border" />
  );
}

/** Small uppercase section header with an optional count and trailing node. */
export function SectionHeader({
  title,
  count,
  trailing,
}: {
  title: string;
  count?: number | string;
  trailing?: React.ReactNode;
}) {
  return (
    <HStack
      accessibilityRole="header"
      className="items-center justify-between bg-background px-4 pt-5 pb-2"
    >
      <HStack className="items-baseline gap-1.5">
        <Text className="font-sans-medium text-[11px] uppercase tracking-widest text-muted-foreground">
          {title}
        </Text>
        {count != null ? (
          <Text className="font-mono text-[11px] text-muted-foreground/70">
            {count}
          </Text>
        ) : null}
      </HStack>
      {trailing}
    </HStack>
  );
}

/** Centered, borderless empty or error state. */
export function EmptyState({
  icon: Icon,
  title,
  message,
  action,
}: {
  icon: LucideIcon;
  title: string;
  message?: string;
  action?: { label: string; onPress: () => void };
}) {
  return (
    <VStack className="items-center gap-3 px-10 py-16">
      <Icon size={22} strokeWidth={1.5} color={themeColors.mutedForeground} />
      <VStack className="items-center gap-1">
        <Text className="font-sans-medium text-sm text-foreground">
          {title}
        </Text>
        {message ? (
          <Text className="text-center text-xs leading-5 text-muted-foreground">
            {message}
          </Text>
        ) : null}
      </VStack>
      {action ? (
        <Pressable
          onPress={action.onPress}
          accessibilityRole="button"
          hitSlop={8}
          className="mt-1 h-8 justify-center rounded-md border border-border px-3 active:bg-secondary"
        >
          <Text className="font-sans-medium text-xs text-foreground">
            {action.label}
          </Text>
        </Pressable>
      ) : null}
    </VStack>
  );
}

/**
 * Footer of a paginated list: a spinner while the next page loads, a manual
 * "Load more" if automatic loading stopped (for example after an error), and
 * a quiet end mark with the total once every page is in.
 */
export function PageFooter({
  loading,
  hasMore,
  onLoadMore,
  total,
  noun,
}: {
  loading: boolean;
  hasMore: boolean;
  onLoadMore: () => void;
  total: number;
  noun: [singular: string, plural: string];
}) {
  if (loading) {
    return (
      <View className="items-center py-5">
        <ActivityIndicator size="small" color={themeColors.mutedForeground} />
      </View>
    );
  }
  if (hasMore) {
    return (
      <Pressable
        onPress={onLoadMore}
        accessibilityRole="button"
        className="items-center py-5 active:opacity-60"
      >
        <Text className="font-sans-medium text-xs text-muted-foreground">
          Load more
        </Text>
      </Pressable>
    );
  }
  if (total < 8) return <View className="h-6" />;
  return (
    <View className="items-center py-5">
      <Text className="font-mono text-[11px] text-muted-foreground/60">
        {total} {total === 1 ? noun[0] : noun[1]}
      </Text>
    </View>
  );
}

/**
 * Placeholder rows shaped like the real ones while the first page loads:
 * two-line project rows with separators, or single-line session rows with a
 * leading dot.
 */
export function SkeletonRows({
  count,
  inset,
  compact = false,
}: {
  count: number;
  inset: number;
  compact?: boolean;
}) {
  return (
    <View accessibilityLabel="Loading" accessibilityRole="progressbar">
      {Array.from({ length: count }).map((_, i) => (
        <View key={i}>
          {compact ? (
            <HStack className="h-11 items-center gap-3 px-4">
              <Skeleton className="h-2 w-2 rounded-full bg-secondary" />
              <Skeleton
                className="h-3 rounded bg-secondary"
                style={{ width: `${58 - (i % 3) * 14}%` }}
              />
              <View className="flex-1" />
              <Skeleton className="h-2.5 w-6 rounded bg-secondary/70" />
            </HStack>
          ) : (
            <>
              <HStack className="items-center gap-3 px-4 py-3">
                <VStack className="flex-1 gap-1.5">
                  <Skeleton
                    className="h-3.5 rounded bg-secondary"
                    style={{ width: `${55 - (i % 3) * 12}%` }}
                  />
                  <Skeleton
                    className="h-2.5 rounded bg-secondary/70"
                    style={{ width: `${38 + (i % 2) * 14}%` }}
                  />
                </VStack>
                <Skeleton className="h-2.5 w-6 rounded bg-secondary/70" />
              </HStack>
              {i < count - 1 ? <RowSeparator inset={inset} /> : null}
            </>
          )}
        </View>
      ))}
    </View>
  );
}

/**
 * Search field in the iOS search bar style: a filled, rounded field with a
 * leading magnifier, a spinner while results load and a clear button.
 */
export function SearchField({
  value,
  onChangeText,
  placeholder,
  busy = false,
}: {
  value: string;
  onChangeText: (text: string) => void;
  placeholder: string;
  busy?: boolean;
}) {
  return (
    <HStack className="h-9 flex-1 items-center gap-2 rounded-lg bg-secondary/70 px-2.5">
      <Search size={14} strokeWidth={2} color={themeColors.mutedForeground} />
      <TextInput
        value={value}
        onChangeText={onChangeText}
        placeholder={placeholder}
        placeholderTextColor={themeColors.mutedForeground}
        autoCapitalize="none"
        autoCorrect={false}
        returnKeyType="search"
        clearButtonMode="never"
        accessibilityLabel={placeholder}
        maxLength={200}
        style={{
          flex: 1,
          color: themeColors.foreground,
          fontFamily: fontFamilies.sans,
          fontSize: 14,
          padding: 0,
        }}
      />
      {busy ? (
        <ActivityIndicator size="small" color={themeColors.mutedForeground} />
      ) : value ? (
        <Pressable
          onPress={() => onChangeText("")}
          accessibilityRole="button"
          accessibilityLabel="Clear search"
          hitSlop={10}
          className="h-4 w-4 items-center justify-center rounded-full bg-muted-foreground/50"
        >
          <X size={10} strokeWidth={3} color={themeColors.background} />
        </Pressable>
      ) : null}
    </HStack>
  );
}

export type SortOption<T extends string> = {
  id: T;
  label: string;
  detail: string;
};

/**
 * Icon button that opens a bottom action sheet of sort orders, with a check
 * on the current one. The button shows the current order's short label.
 */
export function SortMenu<T extends string>({
  options,
  value,
  onChange,
  hapticsEnabled,
}: {
  options: readonly SortOption<T>[];
  value: T;
  onChange: (next: T) => void;
  hapticsEnabled: boolean;
}) {
  const [open, setOpen] = useState(false);
  const current = options.find((o) => o.id === value) ?? options[0];

  const select = (next: T) => {
    setOpen(false);
    if (next === value) return;
    if (hapticsEnabled) {
      void Haptics.selectionAsync().catch(() => undefined);
    }
    onChange(next);
  };

  return (
    <>
      <Pressable
        onPress={() => setOpen(true)}
        accessibilityRole="button"
        accessibilityLabel={`Sorted by ${current.detail}. Change sort order.`}
        hitSlop={4}
        className="h-9 flex-row items-center gap-1.5 rounded-lg bg-secondary/70 px-2.5 active:opacity-70"
      >
        <ArrowUpDown
          size={13}
          strokeWidth={2}
          color={themeColors.mutedForeground}
        />
        <Text className="font-sans-medium text-xs text-foreground">
          {current.label}
        </Text>
      </Pressable>

      <Modal
        visible={open}
        transparent
        animationType="fade"
        onRequestClose={() => setOpen(false)}
      >
        <Pressable
          onPress={() => setOpen(false)}
          className="flex-1 justify-end bg-black/60 px-4 pb-8"
        >
          <View
            onStartShouldSetResponder={() => true}
            className="overflow-hidden rounded-2xl border border-border bg-card"
          >
            <Text className="px-4 pt-3 pb-1 font-sans-medium text-[11px] uppercase tracking-widest text-muted-foreground">
              Sort sessions
            </Text>
            {options.map((option, i) => {
              const selected = option.id === value;
              return (
                <Pressable
                  key={option.id}
                  onPress={() => select(option.id)}
                  accessibilityRole="menuitem"
                  accessibilityState={{ selected }}
                  className={`flex-row items-center justify-between px-4 py-3 active:bg-secondary/40 ${
                    i > 0 ? "border-t border-border/70" : ""
                  }`}
                >
                  <Text className="text-sm text-foreground">
                    {option.detail}
                  </Text>
                  {selected ? (
                    <Check
                      size={15}
                      strokeWidth={2.2}
                      color={themeColors.foreground}
                    />
                  ) : null}
                </Pressable>
              );
            })}
          </View>
        </Pressable>
      </Modal>
    </>
  );
}
