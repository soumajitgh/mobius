import type { LucideIcon } from "lucide-react-native";
import React from "react";
import { ActivityIndicator, View } from "react-native";

import { GroupedRow } from "@/components/grouped-list";
import { Button, ButtonText } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { HStack } from "@/components/ui/hstack";
import { Skeleton } from "@/components/ui/skeleton";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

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
    <Card className="mx-4 mt-3 flex-row items-start gap-2.5">
      <View className="pt-0.5">
        <Icon
          size={16}
          strokeWidth={1.75}
          color={themeColors.mutedForeground}
        />
      </View>
      <VStack className="min-w-0 flex-1 gap-1">
        <Text className="font-sans-medium text-sm text-foreground">
          {title}
        </Text>
        {message ? (
          <Text className="text-[13px] leading-[18px] text-muted-foreground">
            {message}
          </Text>
        ) : null}
        {action ? (
          <Button
            variant="outline"
            size="sm"
            onPress={action.onPress}
            hitSlop={4}
            className="mt-1 min-h-9 self-start rounded-lg px-3"
          >
            <ButtonText className="font-sans-medium">{action.label}</ButtonText>
          </Button>
        ) : null}
      </VStack>
    </Card>
  );
}

export function PageFooter({
  loading,
  hasMore,
  onLoadMore,
}: {
  loading: boolean;
  hasMore: boolean;
  onLoadMore: () => void;
}) {
  if (loading) {
    return (
      <View className="items-center py-3">
        <ActivityIndicator size="small" color={themeColors.mutedForeground} />
      </View>
    );
  }
  if (hasMore) {
    return (
      <View className="items-center py-3">
        <Button
          variant="ghost"
          size="sm"
          onPress={onLoadMore}
          className="rounded-xl"
        >
          <ButtonText className="font-sans-medium text-muted-foreground">
            Load more
          </ButtonText>
        </Button>
      </View>
    );
  }
  return null;
}

// Left padding, status dot and space before the session title.
export const SESSION_INSET = 12 + 8 + 10;

export function SkeletonRows({
  count,
  sessions = false,
}: {
  count: number;
  sessions?: boolean;
}) {
  return (
    <View accessibilityLabel="Loading" accessibilityRole="progressbar">
      {Array.from({ length: count }).map((_, i) =>
        sessions ? (
          <GroupedRow
            key={i}
            index={i}
            count={count}
            separatorInset={SESSION_INSET}
          >
            <HStack className="h-11 items-center gap-2.5 px-3">
              <Skeleton className="h-2 w-2 rounded-full bg-secondary" />
              <Skeleton
                className="h-3 rounded bg-secondary"
                style={{ width: `${58 - (i % 3) * 14}%` }}
              />
              <View className="flex-1" />
              <Skeleton className="h-2.5 w-6 rounded bg-secondary" />
            </HStack>
          </GroupedRow>
        ) : (
          <GroupedRow key={i} index={i} count={count} separatorInset={12}>
            <HStack className="items-center px-3 py-3">
              <VStack className="flex-1 gap-2">
                <Skeleton className="h-4 w-1/2 rounded bg-secondary" />
                <Skeleton className="h-3 w-2/3 rounded bg-secondary" />
              </VStack>
              <Skeleton className="h-3 w-16 rounded bg-secondary" />
            </HStack>
          </GroupedRow>
        ),
      )}
    </View>
  );
}
