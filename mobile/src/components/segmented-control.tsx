import * as Haptics from "expo-haptics";
import { Pressable } from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";

export type SegmentOption<T extends string> = {
  id: T;
  label: string;
  count?: number;
  accessibilityLabel?: string;
};

export function SegmentedControl<T extends string>({
  options,
  value,
  onChange,
  hapticsEnabled,
}: {
  options: readonly SegmentOption<T>[];
  value: T;
  onChange: (next: T) => void;
  hapticsEnabled?: boolean;
}) {
  return (
    <HStack
      accessibilityRole="tablist"
      className="rounded-xl border border-border bg-background p-[3px]"
    >
      {options.map((opt) => {
        const active = opt.id === value;
        return (
          <Pressable
            key={opt.id}
            accessibilityRole="tab"
            accessibilityState={{ selected: active }}
            accessibilityLabel={opt.accessibilityLabel}
            hitSlop={{ top: 4, bottom: 4 }}
            onPress={() => {
              if (active) return;
              if (hapticsEnabled) {
                void Haptics.selectionAsync().catch(() => undefined);
              }
              onChange(opt.id);
            }}
            className={`min-h-9 flex-1 flex-row items-center justify-center gap-1.5 rounded-lg py-1 ${
              active
                ? "border border-input bg-secondary"
                : "border border-transparent active:opacity-70"
            }`}
          >
            <Text
              className={`shrink text-center font-sans-medium text-[13px] ${
                active ? "text-foreground" : "text-muted-foreground"
              }`}
            >
              {opt.label}
            </Text>
            {opt.count != null ? (
              <Text className="font-mono text-[11px] text-muted-foreground">
                {opt.count}
              </Text>
            ) : null}
          </Pressable>
        );
      })}
    </HStack>
  );
}
