import React from "react";
import { View } from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";

/* Flush grouped lists. A section's rows share one surface band that runs
   edge to edge: no side margins and no rounded corners, closed top and
   bottom by hairlines. Depth comes from tone, not floating cards: the page
   is the darkest layer, bands sit one step lighter, and only overlays (the
   lifted top bar, sheets) cast shadows. */

/** Label above a band, with an optional count and trailing node. */
export function GroupHeader({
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
      className="items-center justify-between px-4 pt-6 pb-2"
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

/** A whole group: one full-width band around its rows. */
export function GroupSurface({ children }: { children: React.ReactNode }) {
  return <View className="border-y border-border bg-card">{children}</View>;
}

/**
 * One row's slice of a band, for virtualized lists that render a row at a
 * time: the first row closes the top edge, the last the bottom, and every
 * other row starts with an inset hairline.
 */
export function GroupedRow({
  index,
  count,
  separatorInset = 16,
  children,
}: {
  index: number;
  count: number;
  /** Where the hairline above every row but the first starts. */
  separatorInset?: number;
  children: React.ReactNode;
}) {
  const first = index === 0;
  const last = index === count - 1;
  return (
    <View
      className={`border-border bg-card ${first ? "border-t" : ""} ${
        last ? "border-b" : ""
      }`}
    >
      {first ? null : <GroupSeparator inset={separatorInset} />}
      {children}
    </View>
  );
}

/** Hairline between rows of a band, inset to the row text. */
export function GroupSeparator({ inset = 16 }: { inset?: number }) {
  return (
    <View style={{ marginLeft: inset, height: 0.5 }} className="bg-border" />
  );
}
