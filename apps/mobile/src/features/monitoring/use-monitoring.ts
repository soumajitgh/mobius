import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useFocusEffect } from "expo-router";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AppState, type AppStateStatus } from "react-native";

import { useApiClient } from "@/core/providers/api-provider";
import { type components } from "@/core/api";
import { useSettings } from "@/core/settings";

export type MonitoringRange = components["schemas"]["MonitoringRange"];
export type MonitoringSummary = components["schemas"]["MonitoringSummary"];
export type MonitoringSeries = components["schemas"]["MonitoringSeries"];
export type MonitoringSandbox = components["schemas"]["MonitoringSandbox"];

const DEFAULT_RANGE: MonitoringRange = "15m";

// Mobile-tuned polling intervals: noticeably gentler on phone radios than desktop's 2s.
const NORMAL_POLL_MS: Record<MonitoringRange, number> = {
  "15m": 5_000,
  "1h": 30_000,
  "6h": 60_000,
  "24h": 60_000,
  "7d": 300_000,
};

// Global Data Saver polling intervals (when Data Saver is on or OS Low Power Mode is active).
const SAVER_POLL_MS: Record<MonitoringRange, number> = {
  "15m": 15_000,
  "1h": 60_000,
  "6h": 120_000,
  "24h": 180_000,
  "7d": 600_000,
};

const NORMAL_MAX_POINTS = 72;
const SAVER_MAX_POINTS = 48;

export type SeriesBuffer = {
  range: MonitoringRange;
  live: boolean;
  gapMs: number;
  spanMs: number;
  nowMs: number;
  memTotalBytes: number;
  timestamps: number[];
  host: {
    cpu: (number | null)[];
    user: (number | null)[];
    system: (number | null)[];
    other: (number | null)[];
    memUsed: (number | null)[];
    memCache: (number | null)[];
    peak?: (number | null)[];
  };
  sandboxes: {
    sessionId: string;
    name: string;
    slot: number;
    memLimitBytes: number;
    cpu: (number | null)[];
    mem: (number | null)[];
  }[];
  sandboxKey: string;
};

function toSeriesBuffer(data: MonitoringSeries): SeriesBuffer {
  return {
    range: data.range,
    live: data.live,
    gapMs: data.gap_ms,
    spanMs: data.span_ms,
    nowMs: data.now_ms,
    memTotalBytes: data.mem_total_bytes,
    timestamps: data.timestamps.slice(),
    host: {
      cpu: data.host.cpu.slice(),
      user: data.host.user.slice(),
      system: data.host.system.slice(),
      other: data.host.other.slice(),
      memUsed: data.host.mem_used.slice(),
      memCache: data.host.mem_cache.slice(),
      peak: data.host.peak ? data.host.peak.slice() : undefined,
    },
    sandboxes: data.sandboxes.map((s) => ({
      sessionId: s.session_id,
      name: s.name,
      slot: s.slot,
      memLimitBytes: s.mem_limit_bytes,
      cpu: s.cpu.slice(),
      mem: s.mem.slice(),
    })),
    sandboxKey: data.sandboxes.map((s) => s.session_id).join(","),
  };
}

/**
 * Merges an incremental series delta into the local buffer. Returns null if
 * the sandbox set changed and a full window refetch is required.
 */
function mergeSeriesDelta(
  prev: SeriesBuffer,
  delta: MonitoringSeries,
): SeriesBuffer | null {
  const nextKey = delta.sandboxes.map((s) => s.session_id).join(",");
  if (prev.range !== delta.range || prev.sandboxKey !== nextKey) {
    return null;
  }

  const timestamps = prev.timestamps.slice();
  const host = {
    cpu: prev.host.cpu.slice(),
    user: prev.host.user.slice(),
    system: prev.host.system.slice(),
    other: prev.host.other.slice(),
    memUsed: prev.host.memUsed.slice(),
    memCache: prev.host.memCache.slice(),
    peak: prev.host.peak ? prev.host.peak.slice() : undefined,
  };
  const sandboxes = prev.sandboxes.map((s) => ({
    ...s,
    cpu: s.cpu.slice(),
    mem: s.mem.slice(),
  }));

  for (let i = 0; i < delta.timestamps.length; i++) {
    const t = delta.timestamps[i];
    const lastIdx = timestamps.length - 1;
    let rowIdx: number;
    if (lastIdx >= 0 && t === timestamps[lastIdx]) {
      rowIdx = lastIdx;
    } else if (lastIdx < 0 || t > timestamps[lastIdx]) {
      timestamps.push(t);
      rowIdx = timestamps.length - 1;
      host.cpu.push(null);
      host.user.push(null);
      host.system.push(null);
      host.other.push(null);
      host.memUsed.push(null);
      host.memCache.push(null);
      if (host.peak) host.peak.push(null);
      for (const s of sandboxes) {
        s.cpu.push(null);
        s.mem.push(null);
      }
    } else {
      continue;
    }

    host.cpu[rowIdx] = delta.host.cpu[i] ?? null;
    host.user[rowIdx] = delta.host.user[i] ?? null;
    host.system[rowIdx] = delta.host.system[i] ?? null;
    host.other[rowIdx] = delta.host.other[i] ?? null;
    host.memUsed[rowIdx] = delta.host.mem_used[i] ?? null;
    host.memCache[rowIdx] = delta.host.mem_cache[i] ?? null;
    if (host.peak && delta.host.peak) {
      host.peak[rowIdx] = delta.host.peak[i] ?? null;
    }
    for (let sIdx = 0; sIdx < sandboxes.length; sIdx++) {
      const incoming = delta.sandboxes[sIdx];
      if (!incoming) continue;
      sandboxes[sIdx].cpu[rowIdx] = incoming.cpu[i] ?? null;
      sandboxes[sIdx].mem[rowIdx] = incoming.mem[i] ?? null;
      sandboxes[sIdx].memLimitBytes = incoming.mem_limit_bytes;
    }
  }

  // Trim points that aged out of the selected time window.
  const cutoff = delta.now_ms - delta.span_ms;
  let drop = 0;
  while (drop < timestamps.length && timestamps[drop] < cutoff) {
    drop++;
  }
  if (drop > 0) {
    timestamps.splice(0, drop);
    host.cpu.splice(0, drop);
    host.user.splice(0, drop);
    host.system.splice(0, drop);
    host.other.splice(0, drop);
    host.memUsed.splice(0, drop);
    host.memCache.splice(0, drop);
    host.peak?.splice(0, drop);
    for (const s of sandboxes) {
      s.cpu.splice(0, drop);
      s.mem.splice(0, drop);
    }
  }

  return {
    range: delta.range,
    live: delta.live,
    gapMs: delta.gap_ms,
    spanMs: delta.span_ms,
    nowMs: delta.now_ms,
    memTotalBytes: delta.mem_total_bytes,
    timestamps,
    host,
    sandboxes,
    sandboxKey: nextKey,
  };
}

export function useMonitoring() {
  const api = useApiClient();
  const queryClient = useQueryClient();
  const { isDataSaverActive, settings } = useSettings();
  const [isFocused, setIsFocused] = useState(true);

  useFocusEffect(
    useCallback(() => {
      setIsFocused(true);
      return () => setIsFocused(false);
    }, []),
  );

  const [range, setRange] = useState<MonitoringRange>(DEFAULT_RANGE);
  const [paused, setPaused] = useState(false);
  const [appActive, setAppActive] = useState(
    AppState.currentState === "active",
  );
  const [refreshing, setRefreshing] = useState(false);

  const seriesBufferRef = useRef<SeriesBuffer | null>(null);

  useEffect(() => {
    const sub = AppState.addEventListener("change", (next: AppStateStatus) => {
      setAppActive(next === "active");
    });
    return () => sub.remove();
  }, []);

  const pollingActive = isFocused && appActive && !paused;
  const pollIntervalMs = useMemo(() => {
    if (!pollingActive) return false as const;
    return isDataSaverActive ? SAVER_POLL_MS[range] : NORMAL_POLL_MS[range];
  }, [pollingActive, isDataSaverActive, range]);

  const maxPoints = isDataSaverActive ? SAVER_MAX_POINTS : NORMAL_MAX_POINTS;

  useEffect(() => {
    seriesBufferRef.current = null;
  }, [range, maxPoints]);

  const summaryQuery = useQuery({
    queryKey: ["monitoring", "summary"],
    queryFn: ({ signal }) => api.monitoring.getSummary({ signal }),
    refetchInterval: pollIntervalMs,
    refetchIntervalInBackground: false,
    enabled: isFocused && appActive,
  });

  const seriesQuery = useQuery({
    queryKey: ["monitoring", "series", range, maxPoints],
    queryFn: async ({ signal }) => {
      const existing = seriesBufferRef.current;
      const lastTimestamp =
        existing && existing.range === range && existing.timestamps.length > 0
          ? existing.timestamps[existing.timestamps.length - 1]
          : undefined;

      if (existing && lastTimestamp !== undefined) {
        const delta = await api.monitoring.getSeries({
          range,
          from: new Date(lastTimestamp).toISOString(),
          max_points: maxPoints,
          signal,
        });
        const merged = mergeSeriesDelta(existing, delta);
        if (merged) {
          seriesBufferRef.current = merged;
          return merged;
        }
      }

      const full = await api.monitoring.getSeries({
        range,
        max_points: maxPoints,
        signal,
      });
      const next = toSeriesBuffer(full);
      seriesBufferRef.current = next;
      return next;
    },
    refetchInterval: pollIntervalMs,
    refetchIntervalInBackground: false,
    enabled: isFocused && appActive && summaryQuery.data?.available !== false,
  });

  const refresh = useCallback(async () => {
    setRefreshing(true);
    try {
      api.clearCache();
      seriesBufferRef.current = null;
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["monitoring", "summary"] }),
        queryClient.invalidateQueries({
          queryKey: ["monitoring", "series", range],
        }),
      ]);
    } finally {
      setRefreshing(false);
    }
  }, [api, queryClient, range]);

  const togglePause = useCallback(() => {
    setPaused((p) => !p);
  }, []);

  return {
    range,
    setRange,
    paused,
    togglePause,
    isDataSaverActive,
    hapticsEnabled: settings.hapticsEnabled,
    pollingActive,
    pollIntervalMs: typeof pollIntervalMs === "number" ? pollIntervalMs : null,
    summary: summaryQuery.data,
    series: seriesQuery.data,
    isLoading: summaryQuery.isPending,
    isSeriesLoading: seriesQuery.isPending,
    isFetching: summaryQuery.isFetching || seriesQuery.isFetching,
    summaryError: summaryQuery.error,
    seriesError: seriesQuery.error,
    refreshing,
    refresh,
  };
}
