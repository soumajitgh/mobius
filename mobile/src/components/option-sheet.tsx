import * as Haptics from "expo-haptics";
import { Check } from "lucide-react-native";
import React from "react";
import { useSafeAreaInsets } from "react-native-safe-area-context";

import {
  Actionsheet,
  ActionsheetBackdrop,
  ActionsheetContent,
  ActionsheetDragIndicator,
  ActionsheetDragIndicatorWrapper,
  ActionsheetIcon,
  ActionsheetItem,
  ActionsheetItemText,
} from "@/components/ui/actionsheet";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";

export type Option<T extends string> = {
  id: T;
  label: string;
};

/**
 * Bottom sheet for picking one option on the gluestack Actionsheet. It is
 * flush with the bottom and side edges, its options run edge to edge, and
 * the current one carries a check on a highlighted band.
 */
export function OptionSheet<T extends string>({
  isOpen,
  onClose,
  title,
  options,
  value,
  onChange,
  hapticsEnabled,
}: {
  isOpen: boolean;
  onClose: () => void;
  title: string;
  options: readonly Option<T>[];
  value: T;
  onChange: (next: T) => void;
  hapticsEnabled: boolean;
}) {
  const insets = useSafeAreaInsets();
  const select = (next: T) => {
    onClose();
    if (next === value) return;
    if (hapticsEnabled) {
      void Haptics.selectionAsync().catch(() => undefined);
    }
    onChange(next);
  };

  return (
    <Actionsheet isOpen={isOpen} onClose={onClose}>
      <ActionsheetBackdrop className="bg-black/60" />
      <ActionsheetContent
        className="rounded-t-3xl border-t border-border bg-card px-0 pt-2"
        style={{
          // Keep the last option clear of the home indicator.
          paddingBottom: Math.max(insets.bottom, 12),
          shadowColor: "#000000",
          shadowOpacity: 0.5,
          shadowRadius: 24,
          shadowOffset: { width: 0, height: -8 },
          elevation: 16,
        }}
      >
        <ActionsheetDragIndicatorWrapper className="pb-2">
          <ActionsheetDragIndicator className="h-1 w-9 bg-muted-foreground/40" />
        </ActionsheetDragIndicatorWrapper>
        <Text className="w-full px-5 pt-1 pb-2 font-sans-medium text-[11px] uppercase tracking-widest text-muted-foreground">
          {title}
        </Text>
        {options.map((option) => {
          const selected = option.id === value;
          return (
            <ActionsheetItem
              key={option.id}
              onPress={() => select(option.id)}
              accessibilityRole="menuitem"
              accessibilityState={{ selected }}
              className={`min-h-12 rounded-none px-5 ${selected ? "bg-secondary" : ""}`}
            >
              <ActionsheetItemText className="flex-1 text-[15px]">
                {option.label}
              </ActionsheetItemText>
              {selected ? (
                <ActionsheetIcon
                  as={Check}
                  size={16}
                  color={themeColors.foreground}
                />
              ) : null}
            </ActionsheetItem>
          );
        })}
      </ActionsheetContent>
    </Actionsheet>
  );
}
