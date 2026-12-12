import React from "react";
import { View } from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";

export function GroupHeader({
  title,
  count,
  icon,
}: {
  title: string;
  count?: number | string;
  icon?: React.ReactNode;
}) {
  return (
    <HStack
      accessibilityRole="header"
      className="items-center gap-1.5 px-4 pt-4 pb-2"
    >
      {icon}
      <Text className="font-sans-semibold text-sm tracking-tight text-foreground">
        {title}
      </Text>
      {count != null ? (
        <Text className="font-mono text-xs text-muted-foreground">{count}</Text>
      ) : null}
    </HStack>
  );
}

/** Draw one inset card per section while keeping each row virtualized. */
export function GroupedRow({
  index,
  count,
  separatorInset = 16,
  children,
}: {
  index: number;
  count: number;
  separatorInset?: number;
  children: React.ReactNode;
}) {
  return (
    <View
      className={`mx-4 border-x border-border bg-card ${index === 0 ? "rounded-t-xl border-t" : ""} ${index === count - 1 ? "rounded-b-xl border-b" : ""}`}
    >
      {index > 0 ? (
        <View
          style={{ marginLeft: separatorInset }}
          className="mr-3 h-px bg-border"
        />
      ) : null}
      {children}
    </View>
  );
}
