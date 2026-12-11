import * as Haptics from "expo-haptics";
import { ArrowUpDown, ChevronRight, Search } from "lucide-react-native";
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

import {
  clampPercent,
  formatBytes,
  formatNumber,
  sharePercent,
  usageColor,
  usageLevel,
} from "./format";
import type { MonitoringSandbox } from "./use-monitoring";

type FilterMode = "running" | "all";
type SortMode = "cpu" | "mem";

type SandboxListProps = {
  sandboxes: MonitoringSandbox[];
  onSelect: (sandbox: MonitoringSandbox) => void;
  hapticsEnabled: boolean;
};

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

  // If user chose "running" but 0 are running, keep compact empty/expand state.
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

  const handleFilter = (next: FilterMode) => {
    if (next === filter) return;
    if (hapticsEnabled) {
      void Haptics.selectionAsync().catch(() => undefined);
    }
    setFilter(next);
  };

  if (sandboxes.length === 0) {
    return null;
  }

  return (
    <VStack className="border-t border-border/70 pt-3" space="sm">
      {/* Header row: title + sort control */}
      <HStack className="items-center justify-between gap-2">
        <Text className="font-sans-medium text-xs tracking-wide text-muted-foreground uppercase">
          Sandboxes
        </Text>

        {runningCount > 1 ? (
          <Pressable
            onPress={handleToggleSort}
            className="flex-row items-center gap-1 rounded-full border border-border bg-card px-2.5 py-1 active:opacity-75"
          >
            <ArrowUpDown
              size={11}
              strokeWidth={2}
              color={themeColors.mutedForeground}
            />
            <Text className="font-mono text-[11px] text-muted-foreground uppercase">
              {sortBy}
            </Text>
          </Pressable>
        ) : null}
      </HStack>

      {/* Prominent high-contrast segmented tabs */}
      <HStack className="rounded-xl border border-border bg-card p-1">
        {(
          [
            { id: "running", label: "Running", count: runningCount },
            { id: "all", label: "All", count: sandboxes.length },
          ] as const
        ).map((tab) => {
          const active = filter === tab.id;
          return (
            <Pressable
              key={tab.id}
              onPress={() => handleFilter(tab.id)}
              accessibilityRole="tab"
              accessibilityState={{ selected: active }}
              className={`flex-1 flex-row items-center justify-center gap-1.5 rounded-lg py-1.5 ${
                active ? "bg-primary" : "bg-transparent active:opacity-70"
              }`}
            >
              <Text
                className={`text-xs ${
                  active
                    ? "font-sans-semibold text-primary-foreground"
                    : "font-sans-medium text-muted-foreground"
                }`}
              >
                {tab.label}
              </Text>
              <Box
                className={`rounded-full px-1.5 py-0.5 ${
                  active ? "bg-black/15" : "bg-secondary"
                }`}
              >
                <Text
                  className={`font-mono text-[10px] leading-none ${
                    active
                      ? "font-mono-semibold text-primary-foreground"
                      : "text-muted-foreground"
                  }`}
                >
                  {tab.count}
                </Text>
              </Box>
            </Pressable>
          );
        })}
      </HStack>

      {/* Compact search input when there are many sandboxes */}
      {sandboxes.length > 5 && (filter === "all" || runningCount > 5) ? (
        <HStack className="mt-0.5 items-center gap-2 rounded-full border border-border bg-card px-3 py-1.5">
          <Search
            size={13}
            strokeWidth={2}
            color={themeColors.mutedForeground}
          />
          <TextInput
            value={query}
            onChangeText={setQuery}
            placeholder="Filter sandboxes…"
            placeholderTextColor={themeColors.mutedForeground}
            style={{
              flex: 1,
              color: themeColors.foreground,
              fontFamily: fontFamilies.sans,
              fontSize: 12,
              padding: 0,
            }}
          />
        </HStack>
      ) : null}

      {/* Compact hairline rows */}
      {visible.length === 0 ? (
        <HStack className="items-center justify-between py-2.5">
          <Text className="text-xs text-muted-foreground">
            {query.trim() ? "No matching sandboxes." : "No running sandboxes."}
          </Text>
          {filter === "running" && stoppedCount > 0 && !query.trim() ? (
            <Pressable
              onPress={() => handleFilter("all")}
              className="active:opacity-70"
            >
              <Text className="font-mono text-xs text-foreground">
                Show {stoppedCount} stopped
              </Text>
            </Pressable>
          ) : null}
        </HStack>
      ) : (
        <VStack className="divide-y divide-border/60">
          {visible.map((sb) => {
            const swatch = seriesColorForSlot(sb.slot);
            const memShare = sharePercent(
              sb.mem_used_bytes,
              sb.mem_limit_bytes,
            );
            const metricPct = sortBy === "mem" ? memShare : sb.cpu_percent;
            const barColor = usageColor(usageLevel(metricPct));
            return (
              <Pressable
                key={sb.session_id}
                onPress={() => {
                  if (hapticsEnabled) {
                    void Haptics.selectionAsync().catch(() => undefined);
                  }
                  onSelect(sb);
                }}
                className="py-2.5 active:opacity-70"
              >
                <HStack className="items-center justify-between gap-2">
                  <HStack className="min-w-0 flex-1 items-center gap-2">
                    <Box
                      className="h-2 w-2 rounded-full"
                      style={{
                        backgroundColor: sb.running
                          ? swatch
                          : "rgba(161,161,161,0.3)",
                      }}
                    />
                    <VStack className="min-w-0 flex-1">
                      <Text
                        className="font-sans-medium text-sm text-foreground"
                        numberOfLines={1}
                      >
                        {sb.name}
                      </Text>
                      {sb.project_name ? (
                        <Text
                          className="text-[11px] text-muted-foreground"
                          numberOfLines={1}
                        >
                          {sb.project_name}
                        </Text>
                      ) : null}
                    </VStack>
                  </HStack>

                  {sb.running ? (
                    <HStack className="items-center gap-2.5">
                      <VStack className="items-end">
                        <Text className="font-mono-medium text-xs text-foreground">
                          {sb.warm ? `${formatNumber(sb.cpu_percent)}%` : "—"}
                        </Text>
                        <Text className="font-mono text-[10px] text-muted-foreground">
                          {formatBytes(sb.mem_used_bytes)}
                        </Text>
                      </VStack>
                      <Box className="h-[3px] w-10 overflow-hidden rounded-full bg-secondary">
                        <Box
                          className="h-full rounded-full"
                          style={{
                            width: `${clampPercent(metricPct)}%`,
                            backgroundColor: barColor,
                          }}
                        />
                      </Box>
                      <ChevronRight
                        size={14}
                        strokeWidth={2}
                        color={themeColors.mutedForeground}
                      />
                    </HStack>
                  ) : (
                    <HStack className="items-center gap-1">
                      <Text className="font-mono text-[11px] text-muted-foreground">
                        stopped
                      </Text>
                      <ChevronRight
                        size={13}
                        strokeWidth={2}
                        color={themeColors.mutedForeground}
                      />
                    </HStack>
                  )}
                </HStack>
              </Pressable>
            );
          })}
        </VStack>
      )}
    </VStack>
  );
}
