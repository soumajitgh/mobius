import { ChevronDown } from "lucide-react-native";
import { useState } from "react";
import { Pressable } from "react-native";

import { OptionSheet, type Option } from "@/components/option-sheet";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";

import type { MonitoringRange } from "./use-monitoring";

const RANGE_OPTIONS: Option<MonitoringRange>[] = [
  { id: "15m", label: "Last 15 minutes" },
  { id: "1h", label: "Last hour" },
  { id: "6h", label: "Last 6 hours" },
  { id: "24h", label: "Last 24 hours" },
  { id: "7d", label: "Last 7 days" },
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

  return (
    <>
      <Pressable
        onPress={() => setOpen(true)}
        hitSlop={4}
        accessibilityRole="button"
        accessibilityLabel={`Time range ${value}. Tap to change.`}
        className="h-9 flex-row items-center gap-1.5 rounded-xl border border-border bg-card px-3 active:opacity-80"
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

      <OptionSheet
        isOpen={open}
        onClose={() => setOpen(false)}
        title="Time range"
        options={RANGE_OPTIONS}
        value={value}
        onChange={onChange}
        hapticsEnabled={hapticsEnabled}
      />
    </>
  );
}
