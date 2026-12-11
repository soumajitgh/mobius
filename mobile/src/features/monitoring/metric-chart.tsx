import React, { useMemo, useState } from "react";
import {
  View,
  type GestureResponderEvent,
  type LayoutChangeEvent,
} from "react-native";
import Svg, {
  Circle,
  Defs,
  Line,
  LinearGradient,
  Path,
  Stop,
} from "react-native-svg";

import { Box } from "@/components/ui/box";
import { Card } from "@/components/ui/card";
import { HStack } from "@/components/ui/hstack";
import { Skeleton } from "@/components/ui/skeleton";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

import { formatAxisTime } from "./format";

export type ChartSeriesInput = {
  id: string;
  label: string;
  color: string;
  values: (number | null)[];
  dashed?: boolean;
  fill?: boolean;
};

type MetricChartProps = {
  title: string;
  description?: string;
  readout?: string;
  timestamps: number[];
  series: ChartSeriesInput[];
  gapMs: number;
  spanMs: number;
  maxValue: number;
  formatValue: (value: number) => string;
  isLoading?: boolean;
  emptyMessage?: string;
  height?: number;
};

type Point2D = { x: number; y: number };

const PAD_TOP = 6;
const PAD_BOTTOM = 6;
const PAD_LEFT = 2;
const PAD_RIGHT = 2;

/**
 * Builds a smooth cubic bezier SVG path per contiguous non-gap segment,
 * clamping control points so curves never overshoot below 0 or above plot top.
 */
function buildSmoothSegment(
  pts: Point2D[],
  minY: number,
  maxY: number,
): { line: string; area: string } {
  if (pts.length === 0) return { line: "", area: "" };
  const first = pts[0];
  if (pts.length === 1) {
    return {
      line: `M${first.x.toFixed(1)},${first.y.toFixed(1)}`,
      area: "",
    };
  }

  let d = `M${first.x.toFixed(1)},${first.y.toFixed(1)}`;
  for (let i = 0; i < pts.length - 1; i++) {
    const p0 = pts[Math.max(0, i - 1)];
    const p1 = pts[i];
    const p2 = pts[i + 1];
    const p3 = pts[Math.min(pts.length - 1, i + 2)];

    const cp1x = p1.x + (p2.x - p0.x) / 6;
    const cp1y = Math.min(maxY, Math.max(minY, p1.y + (p2.y - p0.y) / 6));
    const cp2x = p2.x - (p3.x - p1.x) / 6;
    const cp2y = Math.min(maxY, Math.max(minY, p2.y - (p3.y - p1.y) / 6));

    d += ` C${cp1x.toFixed(1)},${cp1y.toFixed(1)} ${cp2x.toFixed(1)},${cp2y.toFixed(1)} ${p2.x.toFixed(1)},${p2.y.toFixed(1)}`;
  }

  const last = pts[pts.length - 1];
  const area = `${d} L${last.x.toFixed(1)},${maxY.toFixed(1)} L${first.x.toFixed(1)},${maxY.toFixed(1)} Z`;
  return { line: d, area };
}

function buildPaths(
  timestamps: number[],
  values: (number | null)[],
  width: number,
  height: number,
  maxValue: number,
  gapMs: number,
): { line: string; area: string } {
  const n = Math.min(timestamps.length, values.length);
  if (n === 0 || width <= 0 || height <= 0 || maxValue <= 0) {
    return { line: "", area: "" };
  }

  const plotW = Math.max(1, width - PAD_LEFT - PAD_RIGHT);
  const plotH = Math.max(1, height - PAD_TOP - PAD_BOTTOM);
  const minT = timestamps[0];
  const maxT = timestamps[n - 1];
  const dt = Math.max(1, maxT - minT);
  const minY = PAD_TOP;
  const maxY = PAD_TOP + plotH;

  const lineParts: string[] = [];
  const areaParts: string[] = [];
  let segment: Point2D[] = [];
  let prevValidIdx = -1;

  const flush = () => {
    if (segment.length > 0) {
      const built = buildSmoothSegment(segment, minY, maxY);
      if (built.line) lineParts.push(built.line);
      if (built.area) areaParts.push(built.area);
      segment = [];
    }
  };

  for (let i = 0; i < n; i++) {
    const raw = values[i];
    if (raw == null || !Number.isFinite(raw)) {
      flush();
      prevValidIdx = -1;
      continue;
    }

    if (prevValidIdx >= 0 && timestamps[i] - timestamps[prevValidIdx] > gapMs) {
      flush();
    }

    const x =
      n === 1
        ? PAD_LEFT + plotW
        : PAD_LEFT + ((timestamps[i] - minT) / dt) * plotW;
    const clamped = Math.min(maxValue, Math.max(0, raw));
    const y = maxY - (clamped / maxValue) * plotH;
    segment.push({ x, y });
    prevValidIdx = i;
  }

  flush();
  return { line: lineParts.join(" "), area: areaParts.join(" ") };
}

export const MetricChart = React.memo(function MetricChart({
  title,
  description,
  readout,
  timestamps,
  series,
  gapMs,
  spanMs,
  maxValue,
  formatValue,
  isLoading = false,
  emptyMessage = "Waiting for samples…",
  height = 148,
}: MetricChartProps) {
  const [plotWidth, setPlotWidth] = useState(0);
  const [scrubIdx, setScrubIdx] = useState<number | null>(null);

  const handleLayout = (event: LayoutChangeEvent) => {
    const nextWidth = Math.round(event.nativeEvent.layout.width);
    if (nextWidth > 0 && nextWidth !== plotWidth) {
      setPlotWidth(nextWidth);
    }
  };

  const safeMax = maxValue > 0 ? maxValue : 100;
  const hasData =
    timestamps.length > 0 &&
    series.some((s) => s.values.some((v) => v != null));

  const computed = useMemo(() => {
    if (!hasData || plotWidth <= 0) return [];
    return series.map((s) => ({
      ...s,
      ...buildPaths(timestamps, s.values, plotWidth, height, safeMax, gapMs),
    }));
  }, [hasData, plotWidth, series, timestamps, height, safeMax, gapMs]);

  const timeLabels = useMemo(() => {
    if (timestamps.length < 2) return null;
    const first = timestamps[0];
    const mid = timestamps[Math.floor(timestamps.length / 2)];
    const last = timestamps[timestamps.length - 1];
    return [
      formatAxisTime(first, spanMs),
      formatAxisTime(mid, spanMs),
      formatAxisTime(last, spanMs),
    ] as const;
  }, [timestamps, spanMs]);

  const gradPrefix = useMemo(
    () => title.toLowerCase().replace(/[^a-z0-9]+/g, "-"),
    [title],
  );

  const handleTouch = (event: GestureResponderEvent) => {
    if (!hasData || plotWidth <= 0 || timestamps.length === 0) return;
    const x = event.nativeEvent.locationX;
    const plotW = Math.max(1, plotWidth - PAD_LEFT - PAD_RIGHT);
    const ratio = Math.min(1, Math.max(0, (x - PAD_LEFT) / plotW));
    const idx = Math.round(ratio * (timestamps.length - 1));
    setScrubIdx(idx);
  };

  const activeIndex =
    scrubIdx !== null && scrubIdx < timestamps.length ? scrubIdx : null;

  const scrubX = useMemo(() => {
    if (activeIndex === null || plotWidth <= 0 || timestamps.length <= 1) {
      return null;
    }
    const plotW = Math.max(1, plotWidth - PAD_LEFT - PAD_RIGHT);
    const minT = timestamps[0];
    const dt = Math.max(1, timestamps[timestamps.length - 1] - minT);
    return PAD_LEFT + ((timestamps[activeIndex] - minT) / dt) * plotW;
  }, [activeIndex, plotWidth, timestamps]);

  const activeReadout = useMemo(() => {
    if (activeIndex === null) {
      return readout ? { value: readout, time: "now" } : null;
    }
    const primary = series[0]?.values[activeIndex];
    const timeStr = formatAxisTime(timestamps[activeIndex], spanMs);
    return {
      value: primary == null ? "—" : formatValue(primary),
      time: timeStr,
    };
  }, [activeIndex, readout, series, timestamps, spanMs, formatValue]);

  const plotH = Math.max(1, height - PAD_TOP - PAD_BOTTOM);

  return (
    <Card size="sm" className="gap-3 p-4">
      {/* Card header: title + description, prominent live/scrub readout */}
      <HStack className="items-start justify-between gap-3">
        <VStack className="min-w-0 flex-1 gap-0.5">
          <Text className="font-sans-semibold text-sm text-foreground">
            {title}
          </Text>
          {description ? (
            <Text className="text-xs text-muted-foreground" numberOfLines={1}>
              {description}
            </Text>
          ) : null}
        </VStack>
        {activeReadout ? (
          <VStack className="items-end gap-0.5">
            <Text className="font-sans-semibold text-lg leading-tight tracking-tight text-foreground tabular-nums">
              {activeReadout.value}
            </Text>
            {activeReadout.time ? (
              <Text className="font-mono text-[10px] text-muted-foreground">
                {activeReadout.time}
              </Text>
            ) : null}
          </VStack>
        ) : null}
      </HStack>

      {/* Legend chips */}
      {series.length > 0 ? (
        <HStack className="flex-wrap gap-1.5">
          {series.map((s) => {
            const val =
              activeIndex !== null ? s.values[activeIndex] : undefined;
            return (
              <HStack
                key={s.id}
                className="items-center gap-1.5 rounded-md border border-border/70 bg-background/40 px-2 py-1"
              >
                <Box
                  className="h-2 w-2 rounded-[2px]"
                  style={{
                    backgroundColor: s.color,
                    opacity: s.dashed ? 0.7 : 1,
                  }}
                />
                <Text
                  className="font-sans-medium text-[11px] text-muted-foreground"
                  numberOfLines={1}
                >
                  {s.label}
                </Text>
                {val != null ? (
                  <Text className="font-mono-medium text-[11px] text-foreground">
                    {formatValue(val)}
                  </Text>
                ) : null}
              </HStack>
            );
          })}
        </HStack>
      ) : null}

      {/* Plot with Y ticks */}
      <HStack className="items-stretch gap-2">
        <VStack className="w-9 justify-between" style={{ height }}>
          <Text className="text-right font-mono text-[10px] text-muted-foreground/80">
            {formatValue(safeMax)}
          </Text>
          <Text className="text-right font-mono text-[10px] text-muted-foreground/80">
            {formatValue(safeMax / 2)}
          </Text>
          <Text className="text-right font-mono text-[10px] text-muted-foreground/80">
            {formatValue(0)}
          </Text>
        </VStack>

        <View
          onLayout={handleLayout}
          onTouchStart={handleTouch}
          onTouchMove={handleTouch}
          onTouchEnd={() => setScrubIdx(null)}
          onTouchCancel={() => setScrubIdx(null)}
          style={{ flex: 1, height }}
          className="justify-center"
        >
          {isLoading ? (
            <Skeleton
              variant="rounded"
              className="w-full rounded-md bg-secondary/60"
              style={{ height: height - 8 }}
            />
          ) : !hasData ? (
            <Text className="text-center text-xs text-muted-foreground">
              {emptyMessage}
            </Text>
          ) : plotWidth > 0 ? (
            <Svg width={plotWidth} height={height}>
              <Defs>
                {computed.map((s) =>
                  s.fill ? (
                    <LinearGradient
                      key={`grad-${s.id}`}
                      id={`${gradPrefix}-${s.id}`}
                      x1="0"
                      y1="0"
                      x2="0"
                      y2="1"
                    >
                      <Stop
                        offset="0%"
                        stopColor={s.color}
                        stopOpacity={0.28}
                      />
                      <Stop
                        offset="100%"
                        stopColor={s.color}
                        stopOpacity={0.0}
                      />
                    </LinearGradient>
                  ) : null,
                )}
              </Defs>

              {/* Hairline horizontal guides */}
              {[0, 0.5, 1].map((ratio) => {
                const y = PAD_TOP + plotH * ratio;
                return (
                  <Line
                    key={ratio}
                    x1={PAD_LEFT}
                    y1={y}
                    x2={plotWidth - PAD_RIGHT}
                    y2={y}
                    stroke={themeColors.border}
                    strokeWidth={1}
                    strokeOpacity={ratio === 1 ? 0.9 : 0.55}
                    strokeDasharray={ratio === 1 ? undefined : "2,3"}
                  />
                );
              })}

              {/* Area fills */}
              {computed.map((s) =>
                s.fill && s.area ? (
                  <Path
                    key={`area-${s.id}`}
                    d={s.area}
                    fill={`url(#${gradPrefix}-${s.id})`}
                  />
                ) : null,
              )}

              {/* Smooth series curves */}
              {computed.map((s) =>
                s.line ? (
                  <Path
                    key={`line-${s.id}`}
                    d={s.line}
                    fill="none"
                    stroke={s.color}
                    strokeWidth={s.dashed ? 1.25 : 1.75}
                    strokeDasharray={s.dashed ? "4,3" : undefined}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                  />
                ) : null,
              )}

              {/* Interactive scrub crosshair */}
              {scrubX !== null && activeIndex !== null ? (
                <>
                  <Line
                    x1={scrubX}
                    y1={PAD_TOP}
                    x2={scrubX}
                    y2={PAD_TOP + plotH}
                    stroke={themeColors.mutedForeground}
                    strokeWidth={1}
                    strokeDasharray="2,2"
                  />
                  {series.map((s) => {
                    const v = s.values[activeIndex];
                    if (v == null || !Number.isFinite(v)) return null;
                    const clamped = Math.min(safeMax, Math.max(0, v));
                    const cy = PAD_TOP + plotH - (clamped / safeMax) * plotH;
                    return (
                      <Circle
                        key={`dot-${s.id}`}
                        cx={scrubX}
                        cy={cy}
                        r={3}
                        fill={s.color}
                        stroke={themeColors.background}
                        strokeWidth={1.5}
                      />
                    );
                  })}
                </>
              ) : null}
            </Svg>
          ) : null}
        </View>
      </HStack>

      {timeLabels ? (
        <HStack className="-mt-1 justify-between pl-11">
          {timeLabels.map((label, idx) => (
            <Text
              key={`${label}-${idx}`}
              className="font-mono text-[10px] text-muted-foreground"
            >
              {label}
            </Text>
          ))}
        </HStack>
      ) : null}
    </Card>
  );
});
