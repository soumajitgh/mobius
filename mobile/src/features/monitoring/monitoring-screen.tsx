import React, { useMemo, useState } from "react";
import { RefreshControl, ScrollView } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ErrorSnackbar } from "@/components/error-snackbar";
import { PageTitle } from "@/components/page-title";
import { Box } from "@/components/ui/box";
import { HStack } from "@/components/ui/hstack";
import { Skeleton, SkeletonText } from "@/components/ui/skeleton";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { seriesColors, themeColors } from "@/core/theme/tokens";

import {
  clampPercent,
  formatBytes,
  formatNumber,
  formatPercent,
  sharePercent,
  splitBytes,
  usageColor,
  usageLevel,
} from "./format";
import { MetricChart, type ChartSeriesInput } from "./metric-chart";
import { RangeDropdown } from "./range-dropdown";
import { SandboxInspectorModal } from "./sandbox-inspector-modal";
import { SandboxList } from "./sandbox-list";
import { useMonitoring } from "./use-monitoring";

function AccentBar({ percent }: { percent: number }) {
  const level = usageLevel(percent);
  const widthPct = `${clampPercent(percent)}%` as const;
  return (
    <Box className="h-[3px] w-full overflow-hidden rounded-full bg-secondary">
      <Box
        className="h-full rounded-full"
        style={{ width: widthPct, backgroundColor: usageColor(level) }}
      />
    </Box>
  );
}

function MonitoringSkeleton() {
  return (
    <VStack space="sm">
      {/* 2x2 hairline metric strip skeleton */}
      <VStack className="border-y border-border/70 py-2.5" space="sm">
        <HStack className="gap-5">
          {[0, 1].map((i) => (
            <VStack key={i} className="flex-1 gap-1.5">
              <HStack className="justify-between">
                <Skeleton className="h-3 w-10 rounded bg-secondary" />
                <Skeleton className="h-2.5 w-14 rounded bg-secondary/70" />
              </HStack>
              <Skeleton className="h-7 w-20 rounded bg-secondary" />
              <Skeleton className="h-[3px] w-full rounded-full bg-secondary/70" />
            </VStack>
          ))}
        </HStack>
        <HStack className="gap-5 border-t border-border/50 pt-2.5">
          {[0, 1].map((i) => (
            <VStack key={i} className="flex-1 gap-1.5">
              <HStack className="justify-between">
                <Skeleton className="h-3 w-12 rounded bg-secondary" />
                <Skeleton className="h-2.5 w-12 rounded bg-secondary/70" />
              </HStack>
              <Skeleton className="h-6 w-16 rounded bg-secondary" />
              <Skeleton className="h-[3px] w-full rounded-full bg-secondary/70" />
            </VStack>
          ))}
        </HStack>
      </VStack>

      {/* Host CPU & Memory chart skeletons */}
      {[0, 1].map((i) => (
        <VStack
          key={i}
          className={i > 0 ? "border-t border-border/60 pt-3" : "pt-1"}
          space="xs"
        >
          <HStack className="justify-between">
            <Skeleton className="h-3 w-20 rounded bg-secondary" />
            <Skeleton className="h-3 w-12 rounded bg-secondary" />
          </HStack>
          <HStack className="gap-3">
            <Skeleton className="h-2.5 w-10 rounded bg-secondary/70" />
            <Skeleton className="h-2.5 w-12 rounded bg-secondary/70" />
          </HStack>
          <Skeleton className="mt-1 h-[140px] w-full rounded-lg bg-secondary/60" />
          <HStack className="justify-between pl-10">
            <Skeleton className="h-2.5 w-12 rounded bg-secondary/60" />
            <Skeleton className="h-2.5 w-12 rounded bg-secondary/60" />
            <Skeleton className="h-2.5 w-12 rounded bg-secondary/60" />
          </HStack>
        </VStack>
      ))}

      {/* Sandboxes list skeleton */}
      <VStack className="border-t border-border/70 pt-3" space="sm">
        <HStack className="justify-between">
          <Skeleton className="h-3 w-20 rounded bg-secondary" />
          <Skeleton className="h-5 w-28 rounded-full bg-secondary" />
        </HStack>
        {[0, 1, 2].map((i) => (
          <HStack key={i} className="items-center justify-between py-1">
            <HStack className="flex-1 items-center gap-2">
              <Skeleton
                variant="circular"
                className="h-2.5 w-2.5 bg-secondary"
              />
              <SkeletonText _lines={1} className="h-3.5 w-36 bg-secondary" />
            </HStack>
            <Skeleton className="h-3.5 w-16 rounded bg-secondary/70" />
          </HStack>
        ))}
      </VStack>
    </VStack>
  );
}

export function MonitoringScreen() {
  const {
    range,
    setRange,
    hapticsEnabled,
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

  const statusDotColor =
    error && !summary
      ? themeColors.destructive
      : !summary
        ? themeColors.statusQueued
        : summary.server.ready
          ? themeColors.statusReady
          : themeColors.destructive;

  const statusDotLabel =
    error && !summary
      ? "Server offline"
      : !summary
        ? "Connecting to server"
        : summary.server.ready
          ? "Server ready"
          : "Server unavailable";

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
        {/* Title + color-coded status dot & pill time-range dropdown on the same row */}
        <HStack className="items-center justify-between gap-3">
          <HStack className="items-center gap-2">
            <PageTitle>monitoring</PageTitle>
            <Box
              accessibilityLabel={statusDotLabel}
              className="mt-1 h-2 w-2 rounded-full"
              style={{ backgroundColor: statusDotColor }}
            />
          </HStack>
          <RangeDropdown
            value={range}
            onChange={setRange}
            hapticsEnabled={hapticsEnabled}
          />
        </HStack>

        {/* Minimal cardless metrics & charts */}
        {isLoading || !summary || (summary.available && !summary.sampled) ? (
          <MonitoringSkeleton />
        ) : !summary.available ? (
          <Text className="py-6 text-center text-xs text-muted-foreground">
            Metrics collector is not enabled on this server.
          </Text>
        ) : summary && host ? (
          <>
            {/* Compact borderless 2x2 metric strip */}
            <VStack className="border-y border-border/70 py-2.5" space="sm">
              <HStack className="gap-5">
                {/* CPU */}
                <VStack className="flex-1 gap-1">
                  <HStack className="items-baseline justify-between">
                    <Text className="font-sans-medium text-[11px] text-muted-foreground">
                      CPU
                    </Text>
                    <Text className="text-[10px] text-muted-foreground tabular-nums">
                      {host.load_1.toFixed(2)} · {host.load_5.toFixed(2)}
                    </Text>
                  </HStack>
                  <HStack className="items-baseline gap-0.5">
                    <Text className="font-sans-semibold text-2xl tracking-tight text-foreground tabular-nums">
                      {formatNumber(host.cpu_percent)}
                    </Text>
                    <Text className="text-xs text-muted-foreground">%</Text>
                  </HStack>
                  <AccentBar percent={host.cpu_percent} />
                </VStack>

                {/* Memory */}
                <VStack className="flex-1 gap-1">
                  <HStack className="items-baseline justify-between">
                    <Text className="font-sans-medium text-[11px] text-muted-foreground">
                      MEM
                    </Text>
                    <Text className="text-[10px] text-muted-foreground tabular-nums">
                      {formatNumber(memShare)}%
                    </Text>
                  </HStack>
                  <HStack className="items-baseline gap-1">
                    <Text className="font-sans-semibold text-2xl tracking-tight text-foreground tabular-nums">
                      {memSplit?.value ?? "0"}
                    </Text>
                    <Text className="text-xs text-muted-foreground">
                      {memSplit?.unit ?? "B"}
                    </Text>
                  </HStack>
                  <AccentBar percent={memShare} />
                  <Text className="text-[10px] text-muted-foreground tabular-nums">
                    of {formatBytes(host.mem_total_bytes)}
                  </Text>
                </VStack>
              </HStack>

              <HStack className="gap-5 border-t border-border/50 pt-2.5">
                {/* Storage */}
                <VStack className="flex-1 gap-1">
                  <HStack className="items-baseline justify-between">
                    <Text className="font-sans-medium text-[11px] text-muted-foreground">
                      DISK
                    </Text>
                    <Text className="text-[10px] text-muted-foreground tabular-nums">
                      {host.disk_total_bytes > 0
                        ? `${formatBytes(diskFree)} free`
                        : "—"}
                    </Text>
                  </HStack>
                  <HStack className="items-baseline gap-0.5">
                    <Text className="font-sans-semibold text-xl tracking-tight text-foreground tabular-nums">
                      {host.disk_total_bytes > 0
                        ? formatNumber(diskShare)
                        : "—"}
                    </Text>
                    {host.disk_total_bytes > 0 ? (
                      <Text className="text-xs text-muted-foreground">%</Text>
                    ) : null}
                  </HStack>
                  {host.disk_total_bytes > 0 ? (
                    <AccentBar percent={diskShare} />
                  ) : null}
                </VStack>

                {/* Sandboxes */}
                <VStack className="flex-1 gap-1">
                  <HStack className="items-baseline justify-between">
                    <Text className="font-sans-medium text-[11px] text-muted-foreground">
                      SANDBOXES
                    </Text>
                    <Text className="text-[10px] text-muted-foreground tabular-nums">
                      {summary.docker_error
                        ? "docker err"
                        : summary.running_sandboxes > 0
                          ? `${formatNumber(summary.sandbox_cores_used)}c`
                          : "idle"}
                    </Text>
                  </HStack>
                  <HStack className="items-baseline gap-1">
                    <Text className="font-sans-semibold text-xl tracking-tight text-foreground tabular-nums">
                      {summary.running_sandboxes}
                    </Text>
                    <Text className="text-xs text-muted-foreground tabular-nums">
                      / {summary.total_sandboxes}
                    </Text>
                  </HStack>
                  <Text className="text-[10px] text-muted-foreground tabular-nums">
                    {summary.running_sandboxes > 0
                      ? `${formatBytes(summary.sandbox_mem_used_bytes)} used`
                      : "none running"}
                  </Text>
                </VStack>
              </HStack>
            </VStack>

            {/* Edge-to-edge Host Charts */}
            <VStack className="divide-y divide-border/60">
              <MetricChart
                title="Host CPU"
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
                readout={formatBytes(host.mem_used_bytes)}
                timestamps={series?.timestamps ?? []}
                series={hostMemSeries}
                gapMs={series?.gapMs ?? 25_000}
                spanMs={series?.spanMs ?? 900_000}
                maxValue={series?.memTotalBytes || host.mem_total_bytes}
                formatValue={(v) => formatBytes(v)}
                isLoading={isSeriesLoading && !series}
              />
            </VStack>

            {/* Scalable Sandboxes leaderboard + tap-to-inspect modal */}
            <SandboxList
              sandboxes={summary.sandboxes}
              onSelect={(sb) => setInspectedSandboxId(sb.session_id)}
              hapticsEnabled={hapticsEnabled}
            />

            <SandboxInspectorModal
              sandbox={inspectedSandbox}
              series={series}
              onClose={() => setInspectedSandboxId(null)}
            />
          </>
        ) : null}
      </ScrollView>

      {/* Bottom red error snackbar */}
      <ErrorSnackbar
        message={visibleError}
        onRetry={handleRetry}
        onDismiss={() => setDismissedError(errorMessage)}
      />
    </SafeAreaView>
  );
}
