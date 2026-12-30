import type { MonitoringRange } from "@mobius/api";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { AlertCircle } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { AdminPage } from "@/features/navigation";
import { MonitoringCharts } from "../components/monitoring-charts";
import { SandboxTable } from "../components/sandbox-table";
import {
  formatBytes,
  formatNumber,
  formatPercent,
  formatUptime,
  meterLevel,
} from "../format";
import {
  monitoringSeriesQueryOptions,
  monitoringSummaryQueryOptions,
} from "../queries";

const DEFAULT_RANGES: { name: MonitoringRange; label: string }[] = [
  { name: "15m", label: "15m" },
  { name: "1h", label: "1h" },
  { name: "6h", label: "6h" },
  { name: "24h", label: "24h" },
  { name: "7d", label: "7d" },
];

function MetricCard({
  label,
  value,
  detail,
  percent,
}: {
  label: string;
  value: string;
  detail: string;
  percent?: number;
}) {
  const level = percent !== undefined ? meterLevel(percent) : "ok";
  return (
    <div className="grid min-w-0 content-between gap-2 rounded-2xl border border-border bg-card p-5">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-medium text-muted-foreground">
          {label}
        </span>
      </div>
      <div className="text-2xl font-semibold tracking-tight tabular-nums">
        {value}
      </div>
      {percent !== undefined ? (
        <div className="h-1.5 w-full overflow-hidden rounded-full bg-secondary">
          <div
            className={cn(
              "h-full rounded-full transition-[width] duration-300",
              level === "critical" && "bg-destructive",
              level === "warning" && "bg-level-warning",
              level === "ok" && "bg-status-ready",
            )}
            style={{ width: `${Math.max(2, Math.min(100, percent))}%` }}
          />
        </div>
      ) : null}
      <p className="truncate text-xs text-muted-foreground" title={detail}>
        {detail}
      </p>
    </div>
  );
}

interface MonitoringPageProps {
  range: MonitoringRange;
}

export function MonitoringPage({ range }: MonitoringPageProps) {
  const summaryQuery = useQuery(monitoringSummaryQueryOptions());
  const available = summaryQuery.data?.available ?? false;
  const seriesQuery = useQuery(monitoringSeriesQueryOptions(range, available));

  const summary = summaryQuery.data;
  const host = summary?.host;
  const ranges = summary?.ranges.length ? summary.ranges : DEFAULT_RANGES;

  const tabs = (
    <nav className="flex items-center gap-1" aria-label="Time range">
      {ranges.map((option) => {
        const active = option.name === range;
        return (
          <Link
            key={option.name}
            to="/monitoring"
            search={option.name === "15m" ? {} : { range: option.name }}
            aria-current={active ? "page" : undefined}
            className={cn(
              "relative flex h-12 items-center px-2.5 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
              active &&
                "text-foreground after:absolute after:inset-x-1 after:bottom-0 after:h-0.5 after:bg-primary",
            )}
          >
            {option.label}
          </Link>
        );
      })}
    </nav>
  );

  const serverPill = summary ? (
    <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
      <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
        <span
          aria-hidden="true"
          className={cn(
            "size-2 rounded-full",
            summary.server.ready ? "bg-status-ready" : "bg-destructive",
          )}
        />
        {summary.server.ready ? "Ready" : "Starting"}
      </span>
      <span className="font-mono">{summary.server.version}</span>
      <span className="tabular-nums">
        Up {formatUptime(summary.server.uptime_seconds)}
      </span>
      {summary.sampled_at ? (
        <span className="hidden tabular-nums sm:inline">
          Updated{" "}
          {new Date(summary.sampled_at).toLocaleTimeString(undefined, {
            hour: "2-digit",
            minute: "2-digit",
            second: "2-digit",
          })}
        </span>
      ) : null}
    </div>
  ) : null;

  const memPct = host
    ? formatPercent(host.mem_used_bytes, host.mem_total_bytes)
    : undefined;
  const diskPct =
    host && host.disk_total_bytes > 0
      ? formatPercent(host.disk_used_bytes, host.disk_total_bytes)
      : undefined;

  return (
    <AdminPage title="Monitoring" width="wide" tabs={tabs} actions={serverPill}>
      <div className="@container grid min-w-0 gap-5">
        {summary?.docker_error ? (
          <Alert variant="destructive">
            <AlertCircle className="size-4" />
            <AlertTitle>Sandbox metrics unavailable</AlertTitle>
            <AlertDescription>
              The server could not read container metrics from Docker.
            </AlertDescription>
          </Alert>
        ) : null}

        {summaryQuery.isPending ? (
          <div className="grid grid-cols-1 gap-4 @[36rem]:grid-cols-2 @[64rem]:grid-cols-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <div
                key={i}
                className="h-32 animate-pulse rounded-2xl border border-border bg-card"
              />
            ))}
          </div>
        ) : summaryQuery.isError ? (
          <div className="rounded-2xl border border-destructive/40 bg-card p-6 text-sm text-destructive">
            Could not load monitoring summary.
          </div>
        ) : !summary?.available ? (
          <div className="rounded-2xl border border-border bg-card p-6 text-sm text-muted-foreground">
            Resource monitoring is not enabled on this server.
          </div>
        ) : (
          <>
            <div className="grid grid-cols-1 gap-4 @[36rem]:grid-cols-2 @[64rem]:grid-cols-4">
              <MetricCard
                label="Host CPU"
                value={host ? `${formatNumber(host.cpu_percent)}%` : "—"}
                percent={host?.cpu_percent}
                detail={
                  host
                    ? `Load ${host.load_1.toFixed(2)} · ${host.load_5.toFixed(2)} · ${host.load_15.toFixed(2)}`
                    : "Waiting for sample"
                }
              />
              <MetricCard
                label="Memory"
                value={host ? formatBytes(host.mem_used_bytes) : "—"}
                percent={memPct}
                detail={
                  host
                    ? [
                        `${formatNumber(memPct ?? 0)}% of ${formatBytes(host.mem_total_bytes)}`,
                        host.mem_cache_bytes > 0
                          ? `${formatBytes(host.mem_cache_bytes)} cache`
                          : null,
                        host.swap_total_bytes > 0
                          ? `${formatBytes(host.swap_used_bytes)} swap`
                          : null,
                      ]
                        .filter(Boolean)
                        .join(" · ")
                    : "Waiting for sample"
                }
              />
              <MetricCard
                label="Disk"
                value={
                  diskPct !== undefined ? `${formatNumber(diskPct)}%` : "—"
                }
                percent={diskPct}
                detail={
                  host && host.disk_total_bytes > 0
                    ? `${formatBytes(Math.max(0, host.disk_total_bytes - host.disk_used_bytes))} free of ${formatBytes(host.disk_total_bytes)}`
                    : "Unavailable"
                }
              />
              <MetricCard
                label="Sandboxes"
                value={`${summary.running_sandboxes} / ${summary.total_sandboxes}`}
                detail={
                  summary.running_sandboxes > 0
                    ? `${formatNumber(summary.sandbox_cores_used)} cores · ${formatBytes(summary.sandbox_mem_used_bytes)} in use`
                    : "None running"
                }
              />
            </div>

            <MonitoringCharts
              series={seriesQuery.data}
              loading={seriesQuery.isPending}
            />

            <SandboxTable sandboxes={summary.sandboxes} />
          </>
        )}
      </div>
    </AdminPage>
  );
}
