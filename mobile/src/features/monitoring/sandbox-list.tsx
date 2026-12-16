import * as Haptics from "expo-haptics";
import {
  ArrowDown,
  ChevronDown,
  ChevronRight,
  Search,
  X,
} from "lucide-react-native";
import React, { useMemo, useState } from "react";
import { Pressable, View } from "react-native";

import { IconButton } from "@/shared/components/icon-button";
import { SearchField } from "@/shared/components/search-field";
import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";
import {
  formatBytes,
  formatPercent,
  sharePercent,
  usageColor,
  usageLevel,
} from "./format";
import { visibleSandboxes, type SortMode } from "./sandbox-filter";
import type { MonitoringSandbox } from "./use-monitoring";

export function SandboxList({
  sandboxes,
  onSelect,
  hapticsEnabled,
  dockerError,
  cores,
  memory,
}: {
  sandboxes: MonitoringSandbox[];
  onSelect: (sandbox: MonitoringSandbox) => void;
  hapticsEnabled: boolean;
  dockerError: boolean;
  cores: number;
  memory: number;
}) {
  const [showStopped, setShowStopped] = useState(false);
  const [sort, setSort] = useState<SortMode>("cpu");
  const [query, setQuery] = useState("");
  const [searchOpen, setSearchOpen] = useState(false);
  const running = sandboxes.filter((s) => s.running).length;
  const stopped = sandboxes.length - running;
  const visible = useMemo(
    () => visibleSandboxes(sandboxes, query, sort, showStopped),
    [sandboxes, query, sort, showStopped],
  );
  const feedback = () => {
    if (hapticsEnabled) void Haptics.selectionAsync().catch(() => undefined);
  };
  if (dockerError && !sandboxes.length) return null;
  const coresLabel = cores < 0.01 ? "<0.01" : String(Number(cores.toFixed(2)));
  const measuring = sandboxes.some((s) => s.running && !s.warm);
  const Chevron = showStopped ? ChevronDown : ChevronRight;
  return (
    <View className="mx-4 mt-3 pt-3 border-t border-border">
      <HStack className="items-center gap-2 min-h-11">
        <View className="flex-1 gap-0.5">
          <Text
            accessibilityRole="header"
            className="font-sans-semibold text-[17px] tracking-tight"
          >
            Sandboxes
          </Text>
          <Text className="text-xs text-muted-foreground">
            {running} of {sandboxes.length} running
            {running && !dockerError
              ? ` · ${measuring ? "Measuring CPU" : coresLabel + (cores === 1 ? " core" : " cores")} · ${formatBytes(memory)}`
              : ""}
          </Text>
        </View>
        {sandboxes.length > 0 && (
          <IconButton
            icon={searchOpen ? X : Search}
            label={searchOpen ? "Close sandbox search" : "Search sandboxes"}
            onPress={() => {
              setQuery("");
              setSearchOpen(!searchOpen);
            }}
          />
        )}
      </HStack>
      {searchOpen && (
        <HStack className="pt-3">
          <SearchField
            autoFocus
            value={query}
            onChangeText={setQuery}
            placeholder="Search sandboxes or projects"
          />
        </HStack>
      )}
      {!sandboxes.length ? (
        <Text className="py-5 text-sm text-muted-foreground">
          No sandboxes yet.
        </Text>
      ) : (
        <>
          {visible.length > 0 && (
            <HStack className="items-center">
              <Text className="flex-1 text-xs text-muted-foreground">
                Session
              </Text>
              {(["cpu", "mem"] as const).map((key) => {
                const label = key === "cpu" ? "CPU" : "Memory";
                const selected = key === sort;
                return (
                  <Pressable
                    key={key}
                    accessibilityRole="button"
                    accessibilityState={{ selected }}
                    accessibilityLabel={`Sort by ${label}, highest first`}
                    onPress={() => {
                      feedback();
                      setSort(key);
                    }}
                    className={`min-h-11 flex-row items-center justify-end gap-1 ${key === "cpu" ? "w-[23%]" : "w-[29%]"}`}
                  >
                    {selected && (
                      <ArrowDown color={themeColors.primary} size={13} />
                    )}
                    <Text
                      className={`font-sans-medium text-xs ${selected ? "text-primary" : "text-muted-foreground"}`}
                    >
                      {label}
                    </Text>
                  </Pressable>
                );
              })}
            </HStack>
          )}
          {visible.map((sb) => (
            <Pressable
              key={sb.session_id}
              accessibilityRole="button"
              accessibilityHint="Inspect sandbox"
              onPress={() => {
                feedback();
                onSelect(sb);
              }}
              className="min-h-16 py-2 flex-row items-center active:opacity-60"
            >
              <View className="flex-1 gap-1">
                <Text
                  className="font-sans-medium text-[15px] leading-5"
                  numberOfLines={1}
                >
                  {sb.name || "Untitled session"}
                </Text>
                <Text
                  className="text-[13px] leading-4 text-muted-foreground"
                  numberOfLines={1}
                >
                  {[
                    sb.project_name,
                    !sb.running
                      ? "Stopped"
                      : !sb.warm
                        ? "Measuring…"
                        : sb.project_name
                          ? null
                          : sb.status,
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </Text>
              </View>
              {sb.running ? (
                <>
                  <Reading
                    width="23%"
                    value={sb.warm ? formatPercent(sb.cpu_percent) : "—"}
                    percent={sb.warm ? sb.cpu_percent : 0}
                  />
                  <Reading
                    width="29%"
                    value={formatBytes(sb.mem_used_bytes)}
                    percent={sharePercent(
                      sb.mem_used_bytes,
                      sb.mem_limit_bytes,
                    )}
                  />
                </>
              ) : (
                <ChevronRight color={themeColors.mutedForeground} size={16} />
              )}
            </Pressable>
          ))}
          {!visible.length && (
            <Text className="mt-4 text-sm text-muted-foreground">
              {query.trim()
                ? "No matching sandboxes."
                : "No sandboxes are running."}
            </Text>
          )}
          {stopped > 0 && !query.trim() && (
            <Pressable
              accessibilityRole="button"
              accessibilityState={{ expanded: showStopped }}
              className="min-h-12 flex-row items-center gap-1.5 active:opacity-60"
              onPress={() => {
                feedback();
                setShowStopped(!showStopped);
              }}
            >
              <Text className="text-[13px] font-sans-medium text-muted-foreground">
                {showStopped ? "Hide" : "Show"} {stopped} stopped
              </Text>
              <Chevron color={themeColors.mutedForeground} size={14} />
            </Pressable>
          )}
        </>
      )}
    </View>
  );
}

function Reading({
  width,
  value,
  percent,
}: {
  width: `${number}%`;
  value: string;
  percent: number;
}) {
  const level = usageLevel(percent);
  return (
    <Text
      numberOfLines={1}
      adjustsFontSizeToFit
      className="font-sans-medium text-[13px] tabular-nums text-right"
      style={{
        width,
        color: level === "ok" ? themeColors.foreground : usageColor(level),
      }}
    >
      {value}
    </Text>
  );
}
