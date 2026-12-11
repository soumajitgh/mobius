import { X } from "lucide-react-native";
import React, { useMemo } from "react";
import { Modal, Pressable, ScrollView, View } from "react-native";

import { Box } from "@/components/ui/box";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { seriesColorForSlot, themeColors } from "@/core/theme/tokens";

import {
  clampPercent,
  formatBytes,
  formatNumber,
  formatPercent,
  formatRate,
  sharePercent,
  usageColor,
  usageLevel,
} from "./format";
import { MetricChart, type ChartSeriesInput } from "./metric-chart";
import type { MonitoringSandbox, SeriesBuffer } from "./use-monitoring";

type SandboxInspectorModalProps = {
  sandbox: MonitoringSandbox | null;
  series?: SeriesBuffer;
  onClose: () => void;
};

function HairlineBar({ percent, color }: { percent: number; color: string }) {
  const widthPct = `${clampPercent(percent)}%` as const;
  return (
    <Box className="h-[3px] w-full overflow-hidden rounded-full bg-secondary">
      <Box
        className="h-full rounded-full"
        style={{ width: widthPct, backgroundColor: color }}
      />
    </Box>
  );
}

export function SandboxInspectorModal({
  sandbox,
  series,
  onClose,
}: SandboxInspectorModalProps) {
  const sandboxSeries = useMemo(() => {
    if (!sandbox || !series) return null;
    return (
      series.sandboxes.find((s) => s.sessionId === sandbox.session_id) ?? null
    );
  }, [sandbox, series]);

  const color = sandbox ? seriesColorForSlot(sandbox.slot) : "#338ced";

  const cpuChartSeries = useMemo<ChartSeriesInput[]>(() => {
    if (!sandbox || !sandboxSeries) return [];
    return [
      {
        id: "cpu",
        label: "CPU % of limit",
        color,
        values: sandboxSeries.cpu,
        fill: true,
      },
    ];
  }, [sandbox, sandboxSeries, color]);

  const memChartSeries = useMemo<ChartSeriesInput[]>(() => {
    if (!sandbox || !sandboxSeries) return [];
    return [
      {
        id: "mem",
        label: "Memory in use",
        color,
        values: sandboxSeries.mem,
        fill: true,
      },
    ];
  }, [sandbox, sandboxSeries, color]);

  if (!sandbox) return null;

  const cpuLevel = usageLevel(sandbox.cpu_percent);
  const memShare = sharePercent(
    sandbox.mem_used_bytes,
    sandbox.mem_limit_bytes,
  );
  const memLevel = usageLevel(memShare);
  const memCeiling =
    sandboxSeries?.memLimitBytes || sandbox.mem_limit_bytes || 1024 ** 3;

  return (
    <Modal
      visible={Boolean(sandbox)}
      transparent
      animationType="slide"
      onRequestClose={onClose}
    >
      <Pressable onPress={onClose} className="flex-1 justify-end bg-black/65">
        <View
          onStartShouldSetResponder={() => true}
          className="max-h-[82%] rounded-t-2xl border-t border-border bg-background"
        >
          {/* Drag handle */}
          <Box className="mx-auto mt-2.5 h-1 w-9 rounded-full bg-secondary" />

          {/* Header */}
          <HStack className="items-start justify-between gap-3 border-b border-border/70 px-4 py-3">
            <HStack className="min-w-0 flex-1 items-center gap-2.5">
              <Box
                className="h-2.5 w-2.5 rounded-full"
                style={{
                  backgroundColor: sandbox.running
                    ? color
                    : "rgba(161,161,161,0.35)",
                }}
              />
              <VStack className="min-w-0 flex-1">
                <Text
                  className="font-sans-semibold text-base text-foreground"
                  numberOfLines={1}
                >
                  {sandbox.name}
                </Text>
                <HStack className="items-center gap-1.5">
                  <Text
                    className="font-mono text-[11px]"
                    style={{
                      color: sandbox.running
                        ? themeColors.statusReady
                        : themeColors.mutedForeground,
                    }}
                  >
                    {sandbox.running ? "running" : "stopped"}
                  </Text>
                  {sandbox.project_name ? (
                    <Text
                      className="text-xs text-muted-foreground"
                      numberOfLines={1}
                    >
                      · {sandbox.project_name}
                    </Text>
                  ) : null}
                  {sandbox.running && sandbox.status ? (
                    <Text
                      className="text-xs text-muted-foreground"
                      numberOfLines={1}
                    >
                      · {sandbox.status}
                    </Text>
                  ) : null}
                </HStack>
              </VStack>
            </HStack>

            <Pressable
              onPress={onClose}
              accessibilityLabel="Close sandbox inspector"
              className="h-8 w-8 items-center justify-center rounded-full bg-secondary active:opacity-75"
            >
              <X size={15} strokeWidth={2} color={themeColors.foreground} />
            </Pressable>
          </HStack>

          <ScrollView
            contentContainerClassName="gap-3 px-4 py-3 pb-8"
            showsVerticalScrollIndicator={false}
          >
            {/* Current live metrics */}
            {sandbox.running ? (
              <VStack className="border-b border-border/70 pb-3" space="sm">
                <HStack className="gap-5">
                  <VStack className="flex-1 gap-1">
                    <HStack className="items-baseline justify-between">
                      <Text className="text-[11px] text-muted-foreground">
                        CPU
                      </Text>
                      <Text className="font-mono text-[10px] text-muted-foreground">
                        {sandbox.warm
                          ? `${formatNumber(sandbox.cores)} / ${formatNumber(sandbox.cpu_limit)}c`
                          : "measuring"}
                      </Text>
                    </HStack>
                    <Text className="font-sans-semibold text-xl tracking-tight text-foreground tabular-nums">
                      {sandbox.warm ? formatPercent(sandbox.cpu_percent) : "—"}
                    </Text>
                    <HairlineBar
                      percent={sandbox.warm ? sandbox.cpu_percent : 0}
                      color={usageColor(cpuLevel)}
                    />
                  </VStack>

                  <VStack className="flex-1 gap-1">
                    <HStack className="items-baseline justify-between">
                      <Text className="text-[11px] text-muted-foreground">
                        MEMORY
                      </Text>
                      <Text className="font-mono text-[10px] text-muted-foreground">
                        {formatNumber(memShare)}%
                      </Text>
                    </HStack>
                    <Text className="font-sans-semibold text-xl tracking-tight text-foreground tabular-nums">
                      {formatBytes(sandbox.mem_used_bytes)}
                    </Text>
                    <HairlineBar
                      percent={memShare}
                      color={usageColor(memLevel)}
                    />
                    <Text className="font-mono text-[10px] text-muted-foreground">
                      of {formatBytes(sandbox.mem_limit_bytes)}
                    </Text>
                  </VStack>
                </HStack>

                {/* PIDs & I/O */}
                <HStack className="flex-wrap justify-between gap-y-1 pt-1">
                  <Text className="font-mono text-[11px] text-muted-foreground">
                    PIDs {sandbox.pids}
                    {sandbox.pid_limit > 0 ? `/${sandbox.pid_limit}` : ""}
                  </Text>
                  <Text className="font-mono text-[11px] text-muted-foreground">
                    Net {formatRate(sandbox.net_rx_bytes_per_sec)}↓{" "}
                    {formatRate(sandbox.net_tx_bytes_per_sec)}↑
                  </Text>
                  <Text className="font-mono text-[11px] text-muted-foreground">
                    Disk {formatRate(sandbox.disk_read_bytes_per_sec)}R{" "}
                    {formatRate(sandbox.disk_write_bytes_per_sec)}W
                  </Text>
                </HStack>
              </VStack>
            ) : null}

            {/* Dedicated single-sandbox CPU & Memory charts */}
            {sandboxSeries && series ? (
              <VStack className="divide-y divide-border/60">
                <MetricChart
                  title="Sandbox CPU"
                  readout={
                    sandbox.running && sandbox.warm
                      ? formatPercent(sandbox.cpu_percent)
                      : undefined
                  }
                  timestamps={series.timestamps}
                  series={cpuChartSeries}
                  gapMs={series.gapMs}
                  spanMs={series.spanMs}
                  maxValue={100}
                  formatValue={(v) => `${Math.round(v)}%`}
                  emptyMessage="No CPU samples in this window."
                  height={132}
                />
                <MetricChart
                  title="Sandbox Memory"
                  readout={
                    sandbox.running
                      ? formatBytes(sandbox.mem_used_bytes)
                      : undefined
                  }
                  timestamps={series.timestamps}
                  series={memChartSeries}
                  gapMs={series.gapMs}
                  spanMs={series.spanMs}
                  maxValue={memCeiling}
                  formatValue={(v) => formatBytes(v)}
                  emptyMessage="No memory samples in this window."
                  height={132}
                />
              </VStack>
            ) : (
              <Text className="py-6 text-center text-xs text-muted-foreground">
                No history recorded for this sandbox in the selected range.
              </Text>
            )}
          </ScrollView>
        </View>
      </Pressable>
    </Modal>
  );
}
