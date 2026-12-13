import type { LucideIcon } from "lucide-react-native";
import React from "react";
import { ActivityIndicator, View } from "react-native";

import { Button, ButtonText } from "@/components/ui/button";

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
    <View className="mx-4 mt-8 flex-row items-start gap-2.5">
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
    </View>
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

export function SessionSkeleton() {
  return (
    <View
      accessible
      accessibilityLabel="Loading sessions"
      accessibilityRole="progressbar"
      className="px-4"
    >
      {[2, 3, 1].map((length, day) => (
        <View key={day}>
          <Skeleton className="mt-5 mb-2 h-3 w-20 rounded bg-secondary" />
          {Array.from({ length }, (_, index) => (
            <View key={index} className="min-h-16 flex-row items-center gap-4">
              <View className="flex-1 gap-2">
                <Skeleton
                  className="h-3.5 rounded bg-secondary"
                  style={{ width: `${68 - ((index + day) % 3) * 12}%` }}
                />
                <Skeleton className="h-3 w-24 rounded bg-secondary" />
              </View>
              <Skeleton className="mr-9 h-3 w-12 rounded bg-secondary" />
            </View>
          ))}
        </View>
      ))}
    </View>
  );
}

export function SkeletonRows({ count }: { count: number }) {
  return (
    <View accessibilityLabel="Loading" accessibilityRole="progressbar">
      {Array.from({ length: count }).map((_, i) => (
        <View key={i} className="mx-4 border-b border-border py-3">
          <VStack className="flex-1 gap-2">
            <Skeleton className="h-4 w-1/2 rounded bg-secondary" />
            <Skeleton className="h-3 w-2/3 rounded bg-secondary" />
          </VStack>
        </View>
      ))}
    </View>
  );
}
