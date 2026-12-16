import { Pause, Play } from "lucide-react-native";
import React, { useMemo, useState } from "react";
import { Pressable, RefreshControl, ScrollView, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import {
  ListNotice,
  PageGradient,
  useOnline,
} from "@/shared/components/list-layout";
import { IconButton } from "@/shared/components/icon-button";
import { PageTitle } from "@/shared/components/page-title";

import { HStack } from "@/shared/ui/hstack";
import { Skeleton } from "@/shared/ui/skeleton";
import { Text } from "@/shared/ui/text";

import { seriesColors, themeColors } from "@/core/theme/tokens";

import {
  formatBytes,
  formatNumber,
  formatPercent,
  formatSampleTime,
  sharePercent,
  usageLevel,
  usageColor,
} from "./format";
import { MetricChart, type ChartSeriesInput } from "./metric-chart";
import { UsageBar } from "./primitives";
import { monitoringStatus } from "./monitoring-status";
import { RangeDropdown } from "./range-dropdown";
import { SandboxInspectorModal } from "./sandbox-inspector-modal";
import { SandboxList } from "./sandbox-list";
import { useMonitoring } from "./use-monitoring";

function formatInterval(ms: number): string {
  return ms >= 60_000
    ? `${Math.round(ms / 60_000)}m`
    : `${Math.round(ms / 1000)}s`;
}

function HostValue({
  label,
  value,
  hint,
  percent,
}: {
  label: string;
  value: string;
  hint: string;
  percent?: number;
}) {
  const level = percent == null ? "ok" : usageLevel(percent);
  return (
    <View accessible className="min-w-0 flex-1 gap-1.5">
      <Text className="font-sans-medium text-[13px] text-muted-foreground">
        {label}
      </Text>
      <Text
        adjustsFontSizeToFit
        numberOfLines={1}
        className="font-sans-semibold text-xl tracking-tight tabular-nums"
        style={{
          color: level === "ok" ? themeColors.foreground : usageColor(level),
        }}
      >
        {value}
      </Text>
      <Text
        numberOfLines={1}
        adjustsFontSizeToFit
        className="text-xs text-muted-foreground"
      >
        {hint}
      </Text>
      {percent != null && (
        <UsageBar
          percent={percent}
          color={level === "ok" ? themeColors.ring : usageColor(level)}
        />
      )}
    </View>
  );
}
function MonitoringSkeleton() {
  return (
    <View
      accessible
      accessibilityLabel="Loading monitoring data"
      accessibilityRole="progressbar"
      className="gap-6 px-4 pt-5"
    >
      <HStack className="gap-4">
        {[0, 1, 2].map((i) => (
          <View key={i} className="flex-1 gap-2">
            <Skeleton className="h-3 w-12 rounded bg-secondary" />
            <Skeleton className="h-6 w-20 rounded bg-secondary" />
            <Skeleton className="h-3 w-full rounded bg-secondary" />
          </View>
        ))}
      </HStack>
      <Skeleton className="h-4 w-32 rounded bg-secondary" />
      <Skeleton className="h-36 rounded-xl bg-secondary" />
      <Skeleton className="h-4 w-24 rounded bg-secondary" />
      {[0, 1, 2].map((i) => (
        <HStack key={i} className="items-center justify-between">
          <Skeleton className="h-4 w-36 rounded bg-secondary" />
          <Skeleton className="h-3 w-16 rounded bg-secondary" />
        </HStack>
      ))}
    </View>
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
    summaryError,
    seriesError,
    refreshing,
    refresh,
  } = useMonitoring();

  const [inspectedSandboxId, setInspectedSandboxId] = useState<string | null>(
    null,
  );
  const online = useOnline();
  const [metric, setMetric] = useState<"CPU" | "Memory">("CPU");

  const inspectedSandbox = useMemo(() => {
    if (!inspectedSandboxId || !summary) return null;
    return (
      summary.sandboxes.find((s) => s.session_id === inspectedSandboxId) ?? null
    );
  }, [inspectedSandboxId, summary]);

  const host = summary?.host;
  const memShare = host
    ? sharePercent(host.mem_used_bytes, host.mem_total_bytes)
    : 0;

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
        id: "total",
        label: "Total",
        color: seriesColors[1],
        values: series.host.cpu,
        fill: true,
      },
      {
        id: "user",
        label: "User",
        color: "#a6b9d4",
        values: series.host.user,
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

  const status = monitoringStatus(summary, online, !!summaryError, paused);
  const statusColor =
    !online || paused
      ? themeColors.mutedForeground
      : summaryError || (summary && !summary.server.ready)
        ? themeColors.destructive
        : status === "Live"
          ? themeColors.statusReady
          : themeColors.statusQueued;
  const sampleTime = formatSampleTime(summary?.sampled_at);
  const cadence =
    status === "Live" && pollIntervalMs
      ? `Every ${formatInterval(pollIntervalMs)}${isDataSaverActive ? " · saver" : ""}`
      : null;
  const retry = online
    ? { label: "Retry", onPress: () => void refresh() }
    : undefined;
  const cpu = metric === "CPU";
  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <PageGradient />
      <View className="px-4 pt-2 pb-3 border-b border-border">
        <HStack className="min-h-11 items-center justify-between gap-2 flex-wrap">
          <PageTitle>Monitoring</PageTitle>
          <HStack className="items-center gap-1">
            <RangeDropdown
              value={range}
              onChange={setRange}
              hapticsEnabled={hapticsEnabled}
            />
            <IconButton
              icon={paused ? Play : Pause}
              onPress={togglePause}
              label={paused ? "Resume live updates" : "Pause live updates"}
            />
          </HStack>
        </HStack>
        <HStack className="items-center gap-2">
          <View
            className="h-1.5 w-1.5 rounded-full"
            style={{ backgroundColor: statusColor }}
          />
          <Text className="shrink font-sans text-xs text-muted-foreground">
            {[status, cadence].filter(Boolean).join(" · ")}
          </Text>
          <View className="grow" />
          {sampleTime ? (
            <Text className="text-xs tabular-nums text-muted-foreground">
              {sampleTime}
            </Text>
          ) : null}
        </HStack>
      </View>
      <ScrollView
        className="flex-1"
        contentContainerStyle={{ flexGrow: 1, paddingBottom: 40 }}
        automaticallyAdjustKeyboardInsets
        keyboardShouldPersistTaps="handled"
        keyboardDismissMode="on-drag"
        refreshControl={
          <RefreshControl
            enabled={online}
            refreshing={online && refreshing}
            onRefresh={() => void refresh()}
            tintColor={themeColors.mutedForeground}
            colors={[themeColors.mutedForeground]}
            progressBackgroundColor={themeColors.card}
          />
        }
      >
        {!summary ? (
          !online ? (
            <ListNotice
              title="You’re offline"
              message="Monitoring will resume when you reconnect."
            />
          ) : isLoading ? (
            <MonitoringSkeleton />
          ) : (
            <ListNotice
              title="Couldn’t load monitoring"
              message={
                summaryError?.message || "Check your connection and try again."
              }
              action={retry}
            />
          )
        ) : !summary.available ? (
          <ListNotice
            title="Metrics unavailable"
            message="The metrics collector is disabled on this server."
            action={retry}
          />
        ) : !summary.sampled ? (
          <ListNotice
            title="Waiting for the first sample"
            message={
              paused
                ? "Resume live updates or refresh manually."
                : "Host metrics will appear once the collector reports."
            }
            action={retry}
          />
        ) : (
          <>
            {!online || summaryError ? (
              <ListNotice
                inline
                title={
                  !online
                    ? "Showing cached measurements"
                    : "Couldn’t refresh monitoring"
                }
                message="These values may be out of date."
                action={retry}
              />
            ) : null}
            {host ? (
              <>
                <HStack className="mx-4 py-5 gap-4 border-b border-border">
                  <HostValue
                    label="CPU"
                    value={formatPercent(host.cpu_percent)}
                    hint={`Load ${host.load_1.toFixed(2)} · ${host.load_5.toFixed(2)}`}
                    percent={host.cpu_percent}
                  />
                  <HostValue
                    label="Memory"
                    value={formatBytes(host.mem_used_bytes)}
                    hint={
                      host.mem_total_bytes > 0
                        ? `${formatNumber(memShare)}% of ${formatBytes(host.mem_total_bytes)}`
                        : "No total"
                    }
                    percent={host.mem_total_bytes > 0 ? memShare : undefined}
                  />
                  <HostValue
                    label="Disk"
                    value={hasDisk ? formatPercent(diskShare) : "—"}
                    hint={
                      hasDisk ? `${formatBytes(diskFree)} free` : "Not reported"
                    }
                    percent={hasDisk ? diskShare : undefined}
                  />
                </HStack>
                {seriesError ? (
                  <ListNotice
                    inline
                    title="Couldn’t refresh history"
                    message={
                      series ? "Showing the previous samples." : undefined
                    }
                    action={retry}
                  />
                ) : null}
                {series || (!seriesError && online) ? (
                  <View className="mx-4 pt-2">
                    <MetricChart
                      key={metric + range}
                      title={`Host ${metric}`}
                      titleControl={
                        <HStack
                          accessibilityRole="tablist"
                          className="items-center gap-5"
                        >
                          {(["CPU", "Memory"] as const).map((item) => (
                            <Pressable
                              key={item}
                              accessibilityRole="tab"
                              accessibilityLabel={`Host ${item} history`}
                              accessibilityState={{ selected: item === metric }}
                              className="min-h-11 justify-center active:opacity-70"
                              onPress={() => setMetric(item)}
                            >
                              <Text
                                className={`font-sans-semibold text-[15px] ${metric === item ? "text-primary" : "text-muted-foreground"}`}
                              >
                                {item}
                              </Text>
                            </Pressable>
                          ))}
                        </HStack>
                      }
                      readout={
                        cpu
                          ? formatPercent(host.cpu_percent)
                          : formatBytes(host.mem_used_bytes)
                      }
                      timestamps={series?.timestamps ?? []}
                      series={cpu ? hostCpuSeries : hostMemSeries}
                      gapMs={series?.gapMs ?? 25000}
                      spanMs={series?.spanMs ?? 900000}
                      maxValue={
                        cpu
                          ? 100
                          : series?.memTotalBytes || host.mem_total_bytes
                      }
                      formatValue={
                        cpu ? (value) => Math.round(value) + "%" : formatBytes
                      }
                      isLoading={isSeriesLoading && !series}
                      emptyMessage="No measurements in this range."
                      height={132}
                    />
                  </View>
                ) : null}
              </>
            ) : (
              <ListNotice
                inline
                title="Host metrics unavailable"
                action={retry}
              />
            )}
            {summary.docker_error ? (
              <ListNotice
                inline
                title="Couldn’t read Docker metrics"
                message="Sandbox activity may be incomplete."
                action={retry}
              />
            ) : null}
            <SandboxList
              sandboxes={summary.sandboxes}
              onSelect={(sb) => setInspectedSandboxId(sb.session_id)}
              hapticsEnabled={hapticsEnabled}
              dockerError={summary.docker_error}
              cores={summary.sandbox_cores_used}
              memory={summary.sandbox_mem_used_bytes}
            />
          </>
        )}
      </ScrollView>
      <SandboxInspectorModal
        sandbox={inspectedSandbox}
        historyLoading={isSeriesLoading && online}
        historyUnavailable={!!seriesError || !online}
        series={series}
        onClose={() => setInspectedSandboxId(null)}
      />
    </SafeAreaView>
  );
}
