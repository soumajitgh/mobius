import * as Haptics from "expo-haptics";
import { Check, ChevronDown } from "lucide-react-native";
import React, { useState } from "react";
import { Modal, Pressable, View } from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

import type { MonitoringRange } from "./use-monitoring";

const RANGE_OPTIONS: { id: MonitoringRange; label: string; detail: string }[] =
  [
    { id: "15m", label: "15m", detail: "Last 15 minutes" },
    { id: "1h", label: "1h", detail: "Last hour" },
    { id: "6h", label: "6h", detail: "Last 6 hours" },
    { id: "24h", label: "24h", detail: "Last 24 hours" },
    { id: "7d", label: "7d", detail: "Last 7 days" },
  ];

type RangeDropdownProps = {
  value: MonitoringRange;
  onChange: (next: MonitoringRange) => void;
  hapticsEnabled: boolean;
};

export function RangeDropdown({
  value,
  onChange,
  hapticsEnabled,
}: RangeDropdownProps) {
  const [open, setOpen] = useState(false);

  const handleSelect = (next: MonitoringRange) => {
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
        accessibilityLabel={`Time range ${value}. Tap to change.`}
        className="flex-row items-center gap-1 rounded-full border border-border bg-secondary/80 px-3 py-1 active:opacity-80"
      >
        <Text className="font-mono-medium text-xs text-foreground">
          {value}
        </Text>
        <ChevronDown
          size={13}
          strokeWidth={2}
          color={themeColors.mutedForeground}
        />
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
            <VStack className="divide-y divide-border/70">
              {RANGE_OPTIONS.map((option) => {
                const selected = option.id === value;
                return (
                  <Pressable
                    key={option.id}
                    onPress={() => handleSelect(option.id)}
                    className={`flex-row items-center justify-between px-4 py-3 ${
                      selected ? "bg-secondary/70" : "active:bg-secondary/40"
                    }`}
                  >
                    <HStack className="items-baseline gap-2.5">
                      <Text className="w-9 font-mono-semibold text-sm text-foreground">
                        {option.label}
                      </Text>
                      <Text className="text-xs text-muted-foreground">
                        {option.detail}
                      </Text>
                    </HStack>
                    {selected ? (
                      <Check
                        size={15}
                        strokeWidth={2.2}
                        color={themeColors.statusReady}
                      />
                    ) : null}
                  </Pressable>
                );
              })}
            </VStack>
          </View>
        </Pressable>
      </Modal>
    </>
  );
}
