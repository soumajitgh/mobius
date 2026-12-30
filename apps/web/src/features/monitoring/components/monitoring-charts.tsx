import { useMemo } from "react";
import type { MonitoringSeries } from "@mobius/api";
import {
  Area,
  AreaChart,
  CartesianGrid,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import {
  formatBytes,
  formatChartTime,
  formatNumber,
  seriesColor,
} from "../format";

interface MonitoringChartsProps {
  series: MonitoringSeries | undefined;
  loading: boolean;
}

const TOOLTIP_STYLE = {
  backgroundColor: "var(--popover)",
  borderColor: "var(--border)",
  borderRadius: "0.625rem",
  fontSize: "0.75rem",
  color: "var(--foreground)",
};

export function MonitoringCharts({ series, loading }: MonitoringChartsProps) {
  const hostCpuData = useMemo(() => {
    if (!series) return [];
    return series.timestamps.map((ts, idx) => ({
      ts,
      cpu: series.host.cpu[idx] ?? null,
      user: series.host.user[idx] ?? null,
      system: series.host.system[idx] ?? null,
    }));
  }, [series]);

  const hostMemData = useMemo(() => {
    if (!series) return [];
    return series.timestamps.map((ts, idx) => ({
      ts,
      used: series.host.mem_used[idx] ?? null,
      cache: series.host.mem_cache[idx] ?? null,
    }));
  }, [series]);

  const sandboxCpuData = useMemo(() => {
    if (!series) return [];
    return series.timestamps.map((ts, idx) => {
      const point: Record<string, number | null> = { ts };
      for (const sb of series.sandboxes) {
        point[sb.session_id] = sb.cpu[idx] ?? null;
      }
      return point;
    });
  }, [series]);

  const sandboxMemData = useMemo(() => {
    if (!series) return [];
    return series.timestamps.map((ts, idx) => {
      const point: Record<string, number | null> = { ts };
      for (const sb of series.sandboxes) {
        point[sb.session_id] = sb.mem[idx] ?? null;
      }
      return point;
    });
  }, [series]);

  const spanMs = series?.span_ms ?? 15 * 60 * 1000;
  const sandboxes = series?.sandboxes ?? [];

  if (loading && !series) {
    return (
      <div className="grid grid-cols-1 gap-4 @[54rem]:grid-cols-2">
        {Array.from({ length: 4 }).map((_, i) => (
          <div
            key={i}
            className="h-64 animate-pulse rounded-2xl border border-border bg-card"
          />
        ))}
      </div>
    );
  }

  return (
    <div className="grid grid-cols-1 gap-4 @[54rem]:grid-cols-2">
      {/* Host CPU */}
      <section className="grid min-w-0 gap-3 rounded-2xl border border-border bg-card p-5">
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-sm font-semibold tracking-tight">Host CPU</h3>
          <div className="flex items-center gap-3 text-xs text-muted-foreground">
            <span className="inline-flex items-center gap-1.5">
              <span className="size-2 rounded-full bg-primary" /> Total
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="size-2 rounded-full bg-status-building" /> User
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="size-2 rounded-full bg-status-queued" /> System
            </span>
          </div>
        </div>
        <div className="h-52 w-full min-w-0">
          <ResponsiveContainer width="100%" height="100%">
            <AreaChart
              data={hostCpuData}
              margin={{ top: 6, right: 8, bottom: 0, left: -12 }}
            >
              <CartesianGrid
                stroke="var(--chart-grid)"
                strokeDasharray="3 3"
                vertical={false}
              />
              <XAxis
                dataKey="ts"
                tickFormatter={(v: number) => formatChartTime(v, spanMs)}
                stroke="var(--chart-ink-2)"
                tick={{ fontSize: 11 }}
                minTickGap={36}
              />
              <YAxis
                domain={[0, 100]}
                tickFormatter={(v: number) => `${v}%`}
                stroke="var(--chart-ink-2)"
                tick={{ fontSize: 11 }}
              />
              <Tooltip
                contentStyle={TOOLTIP_STYLE}
                labelFormatter={(ts) => formatChartTime(Number(ts), spanMs)}
                formatter={(value, name) => [
                  value === null || value === undefined
                    ? "—"
                    : `${formatNumber(Number(value))}%`,
                  String(name),
                ]}
              />
              <Area
                type="monotone"
                dataKey="cpu"
                name="Total"
                stroke="var(--primary)"
                fill="var(--primary)"
                fillOpacity={0.14}
                strokeWidth={1.75}
                dot={false}
                connectNulls={false}
                isAnimationActive={false}
              />
              <Area
                type="monotone"
                dataKey="user"
                name="User"
                stroke="var(--status-building)"
                fill="transparent"
                strokeWidth={1.25}
                dot={false}
                connectNulls={false}
                isAnimationActive={false}
              />
              <Area
                type="monotone"
                dataKey="system"
                name="System"
                stroke="var(--status-queued)"
                fill="transparent"
                strokeWidth={1.25}
                dot={false}
                connectNulls={false}
                isAnimationActive={false}
              />
            </AreaChart>
          </ResponsiveContainer>
        </div>
      </section>

      {/* Host Memory */}
      <section className="grid min-w-0 gap-3 rounded-2xl border border-border bg-card p-5">
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-sm font-semibold tracking-tight">Host memory</h3>
          <div className="flex items-center gap-3 text-xs text-muted-foreground">
            <span className="inline-flex items-center gap-1.5">
              <span className="size-2 rounded-full bg-status-ready" /> Used
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="size-2 rounded-full bg-status-building" /> Cache
            </span>
          </div>
        </div>
        <div className="h-52 w-full min-w-0">
          <ResponsiveContainer width="100%" height="100%">
            <AreaChart
              data={hostMemData}
              margin={{ top: 6, right: 8, bottom: 0, left: 4 }}
            >
              <CartesianGrid
                stroke="var(--chart-grid)"
                strokeDasharray="3 3"
                vertical={false}
              />
              <XAxis
                dataKey="ts"
                tickFormatter={(v: number) => formatChartTime(v, spanMs)}
                stroke="var(--chart-ink-2)"
                tick={{ fontSize: 11 }}
                minTickGap={36}
              />
              <YAxis
                domain={[0, series?.mem_total_bytes || "auto"]}
                tickFormatter={(v: number) => formatBytes(v)}
                stroke="var(--chart-ink-2)"
                tick={{ fontSize: 11 }}
                width={60}
              />
              <Tooltip
                contentStyle={TOOLTIP_STYLE}
                labelFormatter={(ts) => formatChartTime(Number(ts), spanMs)}
                formatter={(value, name) => [
                  value === null || value === undefined
                    ? "—"
                    : formatBytes(Number(value)),
                  String(name),
                ]}
              />
              <Area
                type="monotone"
                dataKey="used"
                name="Used"
                stroke="var(--status-ready)"
                fill="var(--status-ready)"
                fillOpacity={0.14}
                strokeWidth={1.75}
                dot={false}
                connectNulls={false}
                isAnimationActive={false}
              />
              <Area
                type="monotone"
                dataKey="cache"
                name="Cache"
                stroke="var(--status-building)"
                fill="transparent"
                strokeWidth={1.25}
                dot={false}
                connectNulls={false}
                isAnimationActive={false}
              />
            </AreaChart>
          </ResponsiveContainer>
        </div>
      </section>

      {/* Sandbox CPU */}
      <section className="grid min-w-0 gap-3 rounded-2xl border border-border bg-card p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-semibold tracking-tight">Sandbox CPU</h3>
          {sandboxes.length > 0 ? (
            <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
              {sandboxes.slice(0, 6).map((sb) => (
                <span
                  key={sb.session_id}
                  className="inline-flex max-w-28 items-center gap-1.5"
                >
                  <span
                    className="size-2 shrink-0 rounded-full"
                    style={{ background: seriesColor(sb.slot) }}
                  />
                  <span className="truncate">{sb.name}</span>
                </span>
              ))}
            </div>
          ) : null}
        </div>
        <div className="h-52 w-full min-w-0">
          {sandboxes.length === 0 ? (
            <div className="grid h-full place-items-center text-xs text-muted-foreground">
              No sandbox CPU samples in this range.
            </div>
          ) : (
            <ResponsiveContainer width="100%" height="100%">
              <LineChart
                data={sandboxCpuData}
                margin={{ top: 6, right: 8, bottom: 0, left: -12 }}
              >
                <CartesianGrid
                  stroke="var(--chart-grid)"
                  strokeDasharray="3 3"
                  vertical={false}
                />
                <XAxis
                  dataKey="ts"
                  tickFormatter={(v: number) => formatChartTime(v, spanMs)}
                  stroke="var(--chart-ink-2)"
                  tick={{ fontSize: 11 }}
                  minTickGap={36}
                />
                <YAxis
                  tickFormatter={(v: number) => `${v}%`}
                  stroke="var(--chart-ink-2)"
                  tick={{ fontSize: 11 }}
                />
                <Tooltip
                  contentStyle={TOOLTIP_STYLE}
                  labelFormatter={(ts) => formatChartTime(Number(ts), spanMs)}
                  formatter={(value, name) => [
                    value === null || value === undefined
                      ? "—"
                      : `${formatNumber(Number(value))}%`,
                    String(name),
                  ]}
                />
                {sandboxes.map((sb) => (
                  <Line
                    key={sb.session_id}
                    type="monotone"
                    dataKey={sb.session_id}
                    name={sb.name}
                    stroke={seriesColor(sb.slot)}
                    strokeWidth={1.75}
                    dot={false}
                    connectNulls={false}
                    isAnimationActive={false}
                  />
                ))}
              </LineChart>
            </ResponsiveContainer>
          )}
        </div>
      </section>

      {/* Sandbox Memory */}
      <section className="grid min-w-0 gap-3 rounded-2xl border border-border bg-card p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-semibold tracking-tight">
            Sandbox memory
          </h3>
        </div>
        <div className="h-52 w-full min-w-0">
          {sandboxes.length === 0 ? (
            <div className="grid h-full place-items-center text-xs text-muted-foreground">
              No sandbox memory samples in this range.
            </div>
          ) : (
            <ResponsiveContainer width="100%" height="100%">
              <LineChart
                data={sandboxMemData}
                margin={{ top: 6, right: 8, bottom: 0, left: 4 }}
              >
                <CartesianGrid
                  stroke="var(--chart-grid)"
                  strokeDasharray="3 3"
                  vertical={false}
                />
                <XAxis
                  dataKey="ts"
                  tickFormatter={(v: number) => formatChartTime(v, spanMs)}
                  stroke="var(--chart-ink-2)"
                  tick={{ fontSize: 11 }}
                  minTickGap={36}
                />
                <YAxis
                  tickFormatter={(v: number) => formatBytes(v)}
                  stroke="var(--chart-ink-2)"
                  tick={{ fontSize: 11 }}
                  width={60}
                />
                <Tooltip
                  contentStyle={TOOLTIP_STYLE}
                  labelFormatter={(ts) => formatChartTime(Number(ts), spanMs)}
                  formatter={(value, name) => [
                    value === null || value === undefined
                      ? "—"
                      : formatBytes(Number(value)),
                    String(name),
                  ]}
                />
                {sandboxes.map((sb) => (
                  <Line
                    key={sb.session_id}
                    type="monotone"
                    dataKey={sb.session_id}
                    name={sb.name}
                    stroke={seriesColor(sb.slot)}
                    strokeWidth={1.75}
                    dot={false}
                    connectNulls={false}
                    isAnimationActive={false}
                  />
                ))}
              </LineChart>
            </ResponsiveContainer>
          )}
        </div>
      </section>
    </div>
  );
}
