import {
  Activity,
  ArrowDownUp,
  Cpu,
  HardDrive,
  MemoryStick,
  X,
} from "lucide-react-native";
import React, { useMemo, useState } from "react";
import { Pressable } from "react-native";

import {
  Actionsheet,
  ActionsheetBackdrop,
  ActionsheetContent,
  ActionsheetDragIndicator,
  ActionsheetDragIndicatorWrapper,
  ActionsheetScrollView,
} from "@/components/ui/actionsheet";
import { Box } from "@/components/ui/box";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { seriesColorForSlot, themeColors } from "@/core/theme/tokens";

import {
  formatBytes,
  formatNumber,
  formatPercent,
  formatRate,
  sharePercent,
  splitBytes,
} from "./format";
import { MetricChart, type ChartSeriesInput } from "./metric-chart";
import { KeyValue, StatCard, StatusBadge } from "./primitives";
import type { MonitoringSandbox, SeriesBuffer } from "./use-monitoring";

type SandboxInspectorModalProps = {
  sandbox: MonitoringSandbox | null;
  series?: SeriesBuffer;
  onClose: () => void;
};

export function SandboxInspectorModal({
  sandbox: liveSandbox,
  series,
  onClose,
}: SandboxInspectorModalProps) {
  // Keep the last sandbox mounted while the sheet animates closed.
  const [retained, setRetained] = useState<MonitoringSandbox | null>(
    liveSandbox,
  );
  if (liveSandbox && liveSandbox !== retained) setRetained(liveSandbox);
  const sandbox = liveSandbox ?? retained;
  const isOpen = Boolean(liveSandbox);

  const sandboxSeries = useMemo(() => {
    if (!sandbox || !series) return null;
    return (
      series.sandboxes.find((s) => s.sessionId === sandbox.session_id) ?? null
    );
  }, [sandbox, series]);

  const color = sandbox ? seriesColorForSlot(sandbox.slot) : "#338ced";

  const cpuChartSeries = useMemo<ChartSeriesInput[]>(() => {
    if (!sandboxSeries) return [];
    return [
      {
        id: "cpu",
        label: "CPU % of limit",
        color,
        values: sandboxSeries.cpu,
        fill: true,
      },
    ];
  }, [sandboxSeries, color]);

  const memChartSeries = useMemo<ChartSeriesInput[]>(() => {
    if (!sandboxSeries) return [];
    return [
      {
        id: "mem",
        label: "Memory in use",
        color,
        values: sandboxSeries.mem,
        fill: true,
      },
    ];
  }, [sandboxSeries, color]);

  if (!sandbox) return null;

  const memShare = sharePercent(
    sandbox.mem_used_bytes,
    sandbox.mem_limit_bytes,
  );
  const memSplit = splitBytes(sandbox.mem_used_bytes);
  const memCeiling =
    sandboxSeries?.memLimitBytes || sandbox.mem_limit_bytes || 1024 ** 3;

  const subtitle = [
    sandbox.project_name,
    sandbox.running && sandbox.status ? sandbox.status : null,
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <Actionsheet isOpen={isOpen} onClose={onClose}>
      <ActionsheetBackdrop className="bg-black/70" />
      <ActionsheetContent className="max-h-[88%] rounded-t-2xl border-t border-border bg-background px-0 pt-1 pb-0">
        <ActionsheetDragIndicatorWrapper className="py-2">
          <ActionsheetDragIndicator className="h-1 w-10 bg-secondary" />
        </ActionsheetDragIndicatorWrapper>

        {/* Header */}
        <HStack className="w-full items-start justify-between gap-3 border-b border-border px-4 pt-1 pb-4">
          <HStack className="min-w-0 flex-1 items-center gap-3">
            <Box
              className="h-10 w-10 items-center justify-center rounded-xl border"
              style={{
                backgroundColor: sandbox.running
                  ? `${color}24`
                  : themeColors.secondary,
                borderColor: sandbox.running
                  ? `${color}59`
                  : themeColors.border,
              }}
            >
              <Box
                className="h-2.5 w-2.5 rounded-full"
                style={{
                  backgroundColor: sandbox.running
                    ? color
                    : themeColors.mutedForeground,
                }}
              />
            </Box>
            <VStack className="min-w-0 flex-1 gap-1">
              <Text
                className="font-sans-semibold text-base text-foreground"
                numberOfLines={1}
              >
                {sandbox.name}
              </Text>
              <HStack className="items-center gap-2">
                <StatusBadge
                  label={sandbox.running ? "Running" : "Stopped"}
                  color={
                    sandbox.running
                      ? themeColors.statusReady
                      : themeColors.mutedForeground
                  }
                />
                {subtitle ? (
                  <Text
                    className="min-w-0 flex-1 text-xs text-muted-foreground"
                    numberOfLines={1}
                  >
                    {subtitle}
                  </Text>
                ) : null}
              </HStack>
            </VStack>
          </HStack>

          <Pressable
            onPress={onClose}
            accessibilityRole="button"
            accessibilityLabel="Close sandbox inspector"
            className="h-8 w-8 items-center justify-center rounded-md border border-border bg-card active:bg-secondary"
          >
            <X size={15} strokeWidth={2} color={themeColors.foreground} />
          </Pressable>
        </HStack>

        <ActionsheetScrollView
          className="w-full"
          contentContainerClassName="gap-3 px-4 pt-4 pb-10"
          showsVerticalScrollIndicator={false}
        >
          {sandbox.running ? (
            <>
              <HStack className="gap-3">
                <StatCard
                  label="CPU"
                  icon={Cpu}
                  value={sandbox.warm ? formatNumber(sandbox.cpu_percent) : "—"}
                  unit={sandbox.warm ? "%" : undefined}
                  hint={
                    sandbox.warm
                      ? `${formatNumber(sandbox.cores)} of ${formatNumber(sandbox.cpu_limit)} cores`
                      : "Measuring…"
                  }
                  percent={sandbox.warm ? sandbox.cpu_percent : 0}
                />
                <StatCard
                  label="Memory"
                  icon={MemoryStick}
                  value={memSplit.value}
                  unit={memSplit.unit}
                  hint={`${formatNumber(memShare)}% of ${formatBytes(sandbox.mem_limit_bytes)}`}
                  percent={memShare}
                />
              </HStack>

              <HStack className="gap-2">
                <KeyValue
                  icon={Activity}
                  label="Processes"
                  value={`${sandbox.pids}${
                    sandbox.pid_limit > 0 ? ` / ${sandbox.pid_limit}` : ""
                  }`}
                />
                <KeyValue
                  icon={ArrowDownUp}
                  label="Network"
                  value={`↓${formatRate(sandbox.net_rx_bytes_per_sec)}  ↑${formatRate(sandbox.net_tx_bytes_per_sec)}`}
                />
              </HStack>
              <HStack className="gap-2">
                <KeyValue
                  icon={HardDrive}
                  label="Disk read"
                  value={formatRate(sandbox.disk_read_bytes_per_sec)}
                />
                <KeyValue
                  icon={HardDrive}
                  label="Disk write"
                  value={formatRate(sandbox.disk_write_bytes_per_sec)}
                />
              </HStack>
            </>
          ) : null}

          {sandboxSeries && series ? (
            <>
              <MetricChart
                title="CPU"
                description="Usage as % of the sandbox CPU limit"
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
                height={128}
              />
              <MetricChart
                title="Memory"
                description={`Resident memory · limit ${formatBytes(memCeiling)}`}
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
                height={128}
              />
            </>
          ) : (
            <VStack className="items-center gap-1 rounded-xl border border-dashed border-border py-8">
              <Text className="font-sans-medium text-sm text-foreground">
                No history
              </Text>
              <Text className="text-xs text-muted-foreground">
                Nothing recorded for this sandbox in the selected range.
              </Text>
            </VStack>
          )}
        </ActionsheetScrollView>
      </ActionsheetContent>
    </Actionsheet>
  );
}
