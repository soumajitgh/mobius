import React from "react";
import { View } from "react-native";

import { Text } from "@/components/ui/text";

/**
 * Section label for the review screens: 13pt muted label, 20pt above and a
 * hairline filling the rest of the row. An optional trailing control sits
 * after the rule.
 */
export function SectionHeading({
  title,
  count,
  trailing,
}: {
  title: string;
  count?: number;
  trailing?: React.ReactNode;
}) {
  return (
    <View className="min-h-11 flex-row items-center gap-3 px-4 pt-5 pb-1">
      <View
        accessibilityRole="header"
        className="flex-row items-center gap-1.5"
      >
        <Text className="font-sans-medium text-[13px] text-muted-foreground">
          {title}
        </Text>
        {count != null ? (
          <Text className="font-mono text-[13px] text-muted-foreground">
            {count}
          </Text>
        ) : null}
      </View>
      <View className="h-px flex-1 bg-border" />
      {trailing}
    </View>
  );
}

/** "+12 −3" line counts, with the words spoken by screen readers. */
export function LineCounts({
  additions,
  deletions,
  size = 13,
}: {
  additions: number;
  deletions: number;
  size?: number;
}) {
  return (
    <View
      accessible
      accessibilityLabel={`${additions} ${additions === 1 ? "line" : "lines"} added, ${deletions} removed`}
      className="flex-row items-center gap-2"
    >
      <Text className="font-mono text-status-ready" style={{ fontSize: size }}>
        +{additions}
      </Text>
      <Text className="font-mono text-destructive" style={{ fontSize: size }}>
        −{deletions}
      </Text>
    </View>
  );
}
