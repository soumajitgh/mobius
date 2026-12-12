import type { LucideIcon } from "lucide-react-native";
import React from "react";
import { ActivityIndicator, View } from "react-native";

import { GroupSeparator, GroupSurface } from "@/components/grouped-list";
import { Button, ButtonText } from "@/components/ui/button";
import { HStack } from "@/components/ui/hstack";
import { Skeleton } from "@/components/ui/skeleton";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

/** Centered empty or error state: a glyph in a soft well, text, an action. */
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
    <VStack className="items-center gap-3 px-10 py-14">
      <View className="h-12 w-12 items-center justify-center rounded-2xl border border-border bg-card">
        <Icon size={20} strokeWidth={1.6} color={themeColors.mutedForeground} />
      </View>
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
        <Button
          variant="outline"
          size="sm"
          onPress={action.onPress}
          className="mt-1 rounded-full px-4"
        >
          <ButtonText className="font-sans-medium">{action.label}</ButtonText>
        </Button>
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
      <View className="items-center py-6">
        <ActivityIndicator size="small" color={themeColors.mutedForeground} />
      </View>
    );
  }
  if (hasMore) {
    return (
      <View className="items-center py-5">
        <Button
          variant="ghost"
          size="sm"
          onPress={onLoadMore}
          className="rounded-full"
        >
          <ButtonText className="font-sans-medium text-muted-foreground">
            Load more
          </ButtonText>
        </Button>
      </View>
    );
  }
  if (total < 8) return <View className="h-6" />;
  return (
    <View className="items-center py-6">
      <Text className="font-mono text-[11px] text-muted-foreground/60">
        {total} {total === 1 ? noun[0] : noun[1]}
      </Text>
    </View>
  );
}

/**
 * Placeholder group shaped like the real one while the first page loads:
 * two-line project rows, or single-line session rows with a leading dot.
 */
export function SkeletonRows({
  count,
  compact = false,
}: {
  count: number;
  compact?: boolean;
}) {
  return (
    <View accessibilityLabel="Loading" accessibilityRole="progressbar">
      <GroupSurface>
        {Array.from({ length: count }).map((_, i) => (
          <View key={i}>
            {i > 0 ? <GroupSeparator inset={compact ? 36 : 16} /> : null}
            {compact ? (
              <HStack className="h-12 items-center gap-3 px-4">
                <Skeleton className="h-2 w-2 rounded-full bg-secondary" />
                <Skeleton
                  className="h-3 rounded bg-secondary"
                  style={{ width: `${58 - (i % 3) * 14}%` }}
                />
                <View className="flex-1" />
                <Skeleton className="h-2.5 w-6 rounded bg-secondary/70" />
              </HStack>
            ) : (
              <HStack className="items-center gap-3 px-4 py-3.5">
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
            )}
          </View>
        ))}
      </GroupSurface>
    </View>
  );
}
