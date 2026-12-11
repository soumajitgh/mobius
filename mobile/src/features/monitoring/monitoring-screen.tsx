import {
  Boxes,
  Cpu,
  HardDrive,
  MemoryStick,
  Pause,
  Play,
  ServerOff,
} from "lucide-react-native";
import React, { useMemo, useState } from "react";
import { RefreshControl, ScrollView } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ErrorSnackbar } from "@/components/error-snackbar";
import { PageTitle } from "@/components/page-title";
import { Box } from "@/components/ui/box";
import { Card } from "@/components/ui/card";
import { HStack } from "@/components/ui/hstack";
import { Skeleton } from "@/components/ui/skeleton";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { seriesColors, themeColors } from "@/core/theme/tokens";

import {
  formatBytes,
  formatNumber,
  formatPercent,
  formatSampleTime,
  sharePercent,
  splitBytes,
} from "./format";
import { MetricChart, type ChartSeriesInput } from "./metric-chart";
import {
  IconButton,
  SegmentedControl,
  StatCard,
  StatusBadge,
  type SegmentOption,
} from "./primitives";
import { SandboxInspectorModal } from "./sandbox-inspector-modal";
import { SandboxList } from "./sandbox-list";
import { useMonitoring, type MonitoringRange } from "./use-monitoring";

const RANGE_OPTIONS: readonly SegmentOption<MonitoringRange>[] = [
  { id: "15m", label: "15m", accessibilityLabel: "Last 15 minutes" },
  { id: "1h", label: "1h", accessibilityLabel: "Last hour" },
  { id: "6h", label: "6h", accessibilityLabel: "Last 6 hours" },
  { id: "24h", label: "24h", accessibilityLabel: "Last 24 hours" },
  { id: "7d", label: "7d", accessibilityLabel: "Last 7 days" },
];

function formatInterval(ms: number): string {
  return ms >= 60_000
    ? `${Math.round(ms / 60_000)}m`
    : `${Math.round(ms / 1000)}s`;
}

function StatCardSkeleton() {
  return (
    <Card size="sm" className="flex-1 gap-3 p-3.5">
      <HStack className="items-center justify-between">
        <Skeleton className="h-3 w-12 rounded bg-secondary" />
        <Skeleton className="h-3.5 w-3.5 rounded bg-secondary" />
      </HStack>
      <Skeleton className="h-7 w-20 rounded-md bg-secondary" />
      <Skeleton className="h-2.5 w-24 rounded bg-secondary/70" />
      <Skeleton className="h-1.5 w-full rounded-full bg-secondary/70" />
    </Card>
  );
}

function MonitoringSkeleton() {
  return (
    <VStack className="gap-3">
      <HStack className="gap-3">
        <StatCardSkeleton />
        <StatCardSkeleton />
      </HStack>
      <HStack className="gap-3">
        <StatCardSkeleton />
        <StatCardSkeleton />
      </HStack>

      {[0, 1].map((i) => (
        <Card key={i} size="sm" className="gap-3 p-4">
          <HStack className="items-start justify-between">
            <VStack className="gap-1.5">
              <Skeleton className="h-3.5 w-24 rounded bg-secondary" />
              <Skeleton className="h-2.5 w-36 rounded bg-secondary/70" />
            </VStack>
            <Skeleton className="h-5 w-14 rounded bg-secondary" />
          </HStack>
          <HStack className="gap-1.5">
            <Skeleton className="h-6 w-16 rounded-md bg-secondary/70" />
            <Skeleton className="h-6 w-20 rounded-md bg-secondary/70" />
          </HStack>
          <Skeleton className="h-[148px] w-full rounded-md bg-secondary/50" />
        </Card>
      ))}

      <Card size="sm" className="gap-3 p-4">
        <VStack className="gap-1.5">
          <Skeleton className="h-3.5 w-24 rounded bg-secondary" />
          <Skeleton className="h-2.5 w-32 rounded bg-secondary/70" />
        </VStack>
        <Skeleton className="h-9 w-full rounded-lg bg-secondary/70" />
        {[0, 1, 2].map((i) => (
          <HStack key={i} className="items-center gap-3 py-1">
            <Skeleton className="h-9 w-9 rounded-lg bg-secondary" />
            <VStack className="flex-1 gap-1.5">
              <Skeleton className="h-3 w-32 rounded bg-secondary" />
              <Skeleton className="h-2.5 w-20 rounded bg-secondary/70" />
            </VStack>
            <Skeleton className="h-3 w-16 rounded bg-secondary/70" />
          </HStack>
        ))}
      </Card>
    </VStack>
  );
}

export function MonitoringScreen() {
  const {
    range,
    setRange,
    paused,
    togglePause,
    isDataSaverActive,
    hapticsEnabled,
    pollIntervalMs,
    summary,
    series,
    isLoading,
    isSeriesLoading,
    error,
    refreshing,
    refresh,
  } = useMonitoring();

  const [inspectedSandboxId, setInspectedSandboxId] = useState<string | null>(
    null,
  );
  const [dismissedError, setDismissedError] = useState<string | null>(null);

  const inspectedSandbox = useMemo(() => {
    if (!inspectedSandboxId || !summary) return null;
    return (
      summary.sandboxes.find((s) => s.session_id === inspectedSandboxId) ?? null
    );
  }, [inspectedSandboxId, summary]);

  const errorMessage = error
    ? error instanceof Error
      ? error.message
      : "Could not load monitoring data."
    : null;
  const visibleError =
    errorMessage && errorMessage !== dismissedError ? errorMessage : null;

  const host = summary?.host;
  const memShare = host
    ? sharePercent(host.mem_used_bytes, host.mem_total_bytes)
    : 0;
  const memSplit = host ? splitBytes(host.mem_used_bytes) : null;
  const hasDisk = Boolean(host && host.disk_total_bytes > 0);
  const diskShare = host
    ? sharePercent(host.disk_used_bytes, host.disk_total_bytes)
    : 0;
  const diskFree = host
    ? Math.max(0, host.disk_total_bytes - host.disk_used_bytes)
    : 0;

  const hostCpuSeries = useMemo<ChartSeriesInput[]>(() => {
    if (!series) return [];
    const list: ChartSeriesInput[] = [
      {
        id: "user",
        label: "User",
        color: seriesColors[1],
        values: series.host.user,
        fill: true,
      },
      {
        id: "system",
        label: "System",
        color: seriesColors[2],
        values: series.host.system,
      },
      {
        id: "other",
        label: "IRQ",
        color: seriesColors[3],
        values: series.host.other,
      },
    ];
    if (series.host.peak) {
      list.push({
        id: "peak",
        label: "Peak",
        color: seriesColors[0],
        values: series.host.peak,
        dashed: true,
      });
    }
    return list;
  }, [series]);

  const hostMemSeries = useMemo<ChartSeriesInput[]>(() => {
    if (!series) return [];
    return [
      {
        id: "used",
        label: "In use",
        color: seriesColors[1],
        values: series.host.memUsed,
        fill: true,
      },
      {
        id: "cache",
        label: "Cache",
        color: seriesColors[2],
        values: series.host.memCache,
      },
    ];
  }, [series]);

  const status =
    error && !summary
      ? {
          label: "Offline",
          color: themeColors.destructive,
          a11y: "Server offline",
        }
      : !summary
        ? {
            label: "Connecting",
            color: themeColors.statusQueued,
            a11y: "Connecting to server",
          }
        : summary.server.ready
          ? {
              label: "Healthy",
              color: themeColors.statusReady,
              a11y: "Server ready",
            }
          : {
              label: "Unavailable",
              color: themeColors.destructive,
              a11y: "Server unavailable",
            };

  const syncLabel = paused
    ? "Paused"
    : pollIntervalMs
      ? `Live · ${formatInterval(pollIntervalMs)}${isDataSaverActive ? " · saver" : ""}`
      : null;
  const sampledAt = formatSampleTime(summary?.sampled_at);

  const handleRetry = () => {
    setDismissedError(null);
    void refresh();
  };

  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <ScrollView
        className="flex-1"
        contentContainerClassName="gap-3 px-4 pt-2 pb-16"
        showsVerticalScrollIndicator={false}
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
            onRefresh={handleRetry}
            tintColor={themeColors.foreground}
          />
        }
      >
        {/* Header */}
        <VStack className="gap-2 pb-1">
          <HStack className="items-center justify-between gap-3">
            <PageTitle>monitoring</PageTitle>
            <IconButton
              icon={paused ? Play : Pause}
              onPress={togglePause}
              accessibilityLabel={
                paused ? "Resume live updates" : "Pause live updates"
              }
            />
          </HStack>
          <HStack className="flex-wrap items-center gap-2">
            <StatusBadge
              label={status.label}
              color={status.color}
              accessibilityLabel={status.a11y}
            />
            {syncLabel ? (
              <HStack className="items-center gap-1.5">
                {!paused ? (
                  <Box className="h-1.5 w-1.5 rounded-full bg-status-ready" />
                ) : null}
                <Text className="font-mono text-[11px] text-muted-foreground">
                  {syncLabel}
                </Text>
              </HStack>
            ) : null}
            {sampledAt ? (
              <Text className="font-mono text-[11px] text-muted-foreground/70">
                · {sampledAt}
              </Text>
            ) : null}
          </HStack>
        </VStack>

        {/* Time range (shadcn Tabs-style segmented control) */}
        <SegmentedControl
          options={RANGE_OPTIONS}
          value={range}
          onChange={setRange}
          hapticsEnabled={hapticsEnabled}
          mono
        />

        {isLoading || !summary || (summary.available && !summary.sampled) ? (
          <MonitoringSkeleton />
        ) : !summary.available ? (
          <Card className="items-center gap-3 border-dashed px-6 py-10">
            <Box className="h-11 w-11 items-center justify-center rounded-xl border border-border bg-secondary">
              <ServerOff
                size={18}
                strokeWidth={1.75}
                color={themeColors.mutedForeground}
              />
            </Box>
            <VStack className="items-center gap-1">
              <Text className="font-sans-semibold text-sm text-foreground">
                Metrics unavailable
              </Text>
              <Text className="text-center text-xs text-muted-foreground">
                The metrics collector is not enabled on this server.
              </Text>
            </VStack>
          </Card>
        ) : host ? (
          <>
            {/* KPI grid */}
            <VStack className="gap-3">
              <HStack className="gap-3">
                <StatCard
                  label="CPU"
                  icon={Cpu}
                  value={formatNumber(host.cpu_percent)}
                  unit="%"
                  hint={`Load ${host.load_1.toFixed(2)} · ${host.load_5.toFixed(2)}`}
                  percent={host.cpu_percent}
                />
                <StatCard
                  label="Memory"
                  icon={MemoryStick}
                  value={memSplit?.value ?? "0"}
                  unit={memSplit?.unit ?? "B"}
                  hint={`${formatNumber(memShare)}% of ${formatBytes(host.mem_total_bytes)}`}
                  percent={memShare}
                />
              </HStack>
              <HStack className="gap-3">
                <StatCard
                  label="Disk"
                  icon={HardDrive}
                  value={hasDisk ? formatNumber(diskShare) : "—"}
                  unit={hasDisk ? "%" : undefined}
                  hint={
                    hasDisk ? `${formatBytes(diskFree)} free` : "Not reported"
                  }
                  percent={hasDisk ? diskShare : null}
                />
                <StatCard
                  label="Sandboxes"
                  icon={Boxes}
                  value={String(summary.running_sandboxes)}
                  unit={`/ ${summary.total_sandboxes}`}
                  hint={
                    summary.docker_error
                      ? "Docker error"
                      : summary.running_sandboxes > 0
                        ? `${formatNumber(summary.sandbox_cores_used)} cores · ${formatBytes(summary.sandbox_mem_used_bytes)}`
                        : "None running"
                  }
                  percent={
                    summary.total_sandboxes > 0
                      ? sharePercent(
                          summary.running_sandboxes,
                          summary.total_sandboxes,
                        )
                      : null
                  }
                  barColor={seriesColors[1]}
                />
              </HStack>
            </VStack>

            {/* Host charts */}
            <MetricChart
              title="Host CPU"
              description="User, system and IRQ time"
              readout={formatPercent(host.cpu_percent)}
              timestamps={series?.timestamps ?? []}
              series={hostCpuSeries}
              gapMs={series?.gapMs ?? 25_000}
              spanMs={series?.spanMs ?? 900_000}
              maxValue={100}
              formatValue={(v) => `${Math.round(v)}%`}
              isLoading={isSeriesLoading && !series}
            />

            <MetricChart
              title="Host Memory"
              description={`In use and cache · ${formatBytes(
                series?.memTotalBytes || host.mem_total_bytes,
              )} total`}
              readout={formatBytes(host.mem_used_bytes)}
              timestamps={series?.timestamps ?? []}
              series={hostMemSeries}
              gapMs={series?.gapMs ?? 25_000}
              spanMs={series?.spanMs ?? 900_000}
              maxValue={series?.memTotalBytes || host.mem_total_bytes}
              formatValue={(v) => formatBytes(v)}
              isLoading={isSeriesLoading && !series}
            />

            <SandboxList
              sandboxes={summary.sandboxes}
              onSelect={(sb) => setInspectedSandboxId(sb.session_id)}
              hapticsEnabled={hapticsEnabled}
            />
          </>
        ) : null}
      </ScrollView>

      {/* Sheet lives outside the ScrollView so it overlays the whole screen */}
      <SandboxInspectorModal
        sandbox={inspectedSandbox}
        series={series}
        onClose={() => setInspectedSandboxId(null)}
      />

      <ErrorSnackbar
        message={visibleError}
        onRetry={handleRetry}
        onDismiss={() => setDismissedError(errorMessage)}
      />
    </SafeAreaView>
  );
}
