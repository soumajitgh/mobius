import * as Haptics from "expo-haptics";
import {
  ArrowDownWideNarrow,
  ChevronRight,
  Search,
  X,
} from "lucide-react-native";
import React, { useMemo, useState } from "react";
import { Pressable, TextInput } from "react-native";

import { Box } from "@/components/ui/box";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import {
  fontFamilies,
  seriesColorForSlot,
  themeColors,
} from "@/core/theme/tokens";

import { formatBytes, formatNumber, sharePercent } from "./format";
import { SectionCard, SegmentedControl, UsageBar } from "./primitives";
import type { MonitoringSandbox } from "./use-monitoring";

type FilterMode = "running" | "all";
type SortMode = "cpu" | "mem";

type SandboxListProps = {
  sandboxes: MonitoringSandbox[];
  onSelect: (sandbox: MonitoringSandbox) => void;
  hapticsEnabled: boolean;
};

function initials(name: string): string {
  const parts = name
    .trim()
    .split(/[\s\-_/.]+/)
    .filter(Boolean);
  if (parts.length === 0) return "?";
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return (parts[0][0] + parts[1][0]).toUpperCase();
}

function hexAlpha(hex: string, alpha: number): string {
  const a = Math.round(Math.min(1, Math.max(0, alpha)) * 255)
    .toString(16)
    .padStart(2, "0");
  return `${hex}${a}`;
}

export function SandboxList({
  sandboxes,
  onSelect,
  hapticsEnabled,
}: SandboxListProps) {
  const [filter, setFilter] = useState<FilterMode>("running");
  const [sortBy, setSortBy] = useState<SortMode>("cpu");
  const [query, setQuery] = useState("");

  const runningCount = useMemo(
    () => sandboxes.filter((s) => s.running).length,
    [sandboxes],
  );
  const stoppedCount = sandboxes.length - runningCount;

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    const filtered = sandboxes.filter((s) => {
      if (filter === "running" && !s.running) return false;
      if (!q) return true;
      return (
        s.name.toLowerCase().includes(q) ||
        (s.project_name?.toLowerCase().includes(q) ?? false)
      );
    });

    return filtered.slice().sort((a, b) => {
      if (a.running !== b.running) return a.running ? -1 : 1;
      if (sortBy === "mem") {
        return b.mem_used_bytes - a.mem_used_bytes;
      }
      return b.cpu_percent - a.cpu_percent;
    });
  }, [sandboxes, filter, sortBy, query]);

  const handleToggleSort = () => {
    if (hapticsEnabled) {
      void Haptics.selectionAsync().catch(() => undefined);
    }
    setSortBy((prev) => (prev === "cpu" ? "mem" : "cpu"));
  };

  if (sandboxes.length === 0) {
    return null;
  }

  const showSearch =
    sandboxes.length > 5 && (filter === "all" || runningCount > 5);

  return (
    <SectionCard
      title="Sandboxes"
      description={`${runningCount} running · ${stoppedCount} stopped`}
      action={
        runningCount > 1 ? (
          <Pressable
            onPress={handleToggleSort}
            accessibilityRole="button"
            accessibilityLabel={`Sorted by ${sortBy}. Tap to sort by ${
              sortBy === "cpu" ? "memory" : "CPU"
            }.`}
            className="h-8 flex-row items-center gap-1.5 rounded-md border border-border bg-background px-2.5 active:bg-secondary"
          >
            <ArrowDownWideNarrow
              size={13}
              strokeWidth={2}
              color={themeColors.mutedForeground}
            />
            <Text className="font-sans-medium text-xs text-foreground">
              {sortBy === "cpu" ? "CPU" : "Memory"}
            </Text>
          </Pressable>
        ) : null
      }
    >
      <SegmentedControl
        options={[
          { id: "running", label: "Running", count: runningCount },
          { id: "all", label: "All", count: sandboxes.length },
        ]}
        value={filter}
        onChange={setFilter}
        hapticsEnabled={hapticsEnabled}
      />

      {showSearch ? (
        <HStack className="h-9 items-center gap-2 rounded-md border border-input bg-background px-3">
          <Search
            size={14}
            strokeWidth={2}
            color={themeColors.mutedForeground}
          />
          <TextInput
            value={query}
            onChangeText={setQuery}
            placeholder="Search sandboxes…"
            placeholderTextColor={themeColors.mutedForeground}
            autoCapitalize="none"
            autoCorrect={false}
            style={{
              flex: 1,
              color: themeColors.foreground,
              fontFamily: fontFamilies.sans,
              fontSize: 13,
              padding: 0,
            }}
          />
          {query ? (
            <Pressable
              onPress={() => setQuery("")}
              accessibilityLabel="Clear search"
              hitSlop={8}
            >
              <X
                size={14}
                strokeWidth={2}
                color={themeColors.mutedForeground}
              />
            </Pressable>
          ) : null}
        </HStack>
      ) : null}

      {visible.length === 0 ? (
        <VStack className="items-center gap-2 rounded-lg border border-dashed border-border py-6">
          <Text className="text-xs text-muted-foreground">
            {query.trim() ? "No matching sandboxes." : "No running sandboxes."}
          </Text>
          {filter === "running" && stoppedCount > 0 && !query.trim() ? (
            <Pressable
              onPress={() => setFilter("all")}
              className="h-8 justify-center rounded-md border border-border bg-background px-3 active:bg-secondary"
            >
              <Text className="font-sans-medium text-xs text-foreground">
                Show {stoppedCount} stopped
              </Text>
            </Pressable>
          ) : null}
        </VStack>
      ) : (
        <VStack className="-mx-1">
          {visible.map((sb, idx) => (
            <SandboxRow
              key={sb.session_id}
              sandbox={sb}
              sortBy={sortBy}
              isLast={idx === visible.length - 1}
              onPress={() => {
                if (hapticsEnabled) {
                  void Haptics.selectionAsync().catch(() => undefined);
                }
                onSelect(sb);
              }}
            />
          ))}
        </VStack>
      )}
    </SectionCard>
  );
}

function SandboxRow({
  sandbox: sb,
  sortBy,
  isLast,
  onPress,
}: {
  sandbox: MonitoringSandbox;
  sortBy: SortMode;
  isLast: boolean;
  onPress: () => void;
}) {
  const swatch = seriesColorForSlot(sb.slot);
  const memShare = sharePercent(sb.mem_used_bytes, sb.mem_limit_bytes);
  const metricPct = sortBy === "mem" ? memShare : sb.cpu_percent;

  return (
    <Pressable
      onPress={onPress}
      accessibilityRole="button"
      accessibilityLabel={`${sb.name}, ${sb.running ? "running" : "stopped"}. Open details.`}
      className={`rounded-lg px-1 py-2.5 active:bg-secondary/60 ${
        isLast ? "" : "border-b border-border/60"
      }`}
    >
      <HStack className="items-center gap-3">
        {/* Avatar-like slot swatch */}
        <Box
          className="h-9 w-9 items-center justify-center rounded-lg border"
          style={{
            backgroundColor: sb.running
              ? hexAlpha(swatch, 0.14)
              : themeColors.secondary,
            borderColor: sb.running
              ? hexAlpha(swatch, 0.35)
              : themeColors.border,
          }}
        >
          <Text
            className="font-mono-semibold text-[11px]"
            style={{
              color: sb.running ? swatch : themeColors.mutedForeground,
            }}
          >
            {initials(sb.name)}
          </Text>
        </Box>

        <VStack className="min-w-0 flex-1 gap-0.5">
          <Text
            className="font-sans-medium text-sm text-foreground"
            numberOfLines={1}
          >
            {sb.name}
          </Text>
          <Text className="text-[11px] text-muted-foreground" numberOfLines={1}>
            {sb.project_name ?? (sb.running ? sb.status : "Stopped")}
          </Text>
        </VStack>

        {sb.running ? (
          <VStack className="w-[84px] items-end gap-1">
            <HStack className="items-baseline gap-1.5">
              <Text className="font-mono-medium text-xs text-foreground">
                {sb.warm ? `${formatNumber(sb.cpu_percent)}%` : "—"}
              </Text>
              <Text className="font-mono text-[10px] text-muted-foreground">
                {formatBytes(sb.mem_used_bytes)}
              </Text>
            </HStack>
            <UsageBar percent={metricPct} className="h-1" />
          </VStack>
        ) : (
          <Box className="rounded-full border border-border px-2 py-0.5">
            <Text className="font-sans-medium text-[10px] text-muted-foreground">
              Stopped
            </Text>
          </Box>
        )}

        <ChevronRight
          size={15}
          strokeWidth={2}
          color={themeColors.mutedForeground}
        />
      </HStack>
    </Pressable>
  );
}
