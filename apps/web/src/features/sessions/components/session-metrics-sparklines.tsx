import { useQuery } from "@tanstack/react-query";
import { sessionMetricsQueryOptions } from "../queries";

function buildSparklinePaths(
  values: (number | null)[],
  maxVal: number,
): { line: string; area: string; latest: number | null } {
  const w = 64;
  const h = 20;
  let latest: number | null = null;
  const pts: { x: number; y: number }[] = [];
  const count = values.length;

  for (let i = 0; i < count; i += 1) {
    const v = values[i];
    if (v === null || v === undefined || !Number.isFinite(v)) continue;
    latest = v;
    const x = count <= 1 ? w : (i / (count - 1)) * w;
    const ratio = maxVal > 0 ? Math.max(0, Math.min(1, v / maxVal)) : 0;
    const y = h - 1 - ratio * (h - 2);
    pts.push({ x, y });
  }

  if (pts.length === 0) {
    return { line: "", area: "", latest };
  }

  const line = pts
    .map((p, i) => `${i === 0 ? "M" : "L"}${p.x.toFixed(1)} ${p.y.toFixed(1)}`)
    .join(" ");
  const area = `${line} L${pts[pts.length - 1].x.toFixed(1)} ${h} L${pts[0].x.toFixed(1)} ${h} Z`;
  return { line, area, latest };
}

function formatCompactMem(bytes: number | null): string {
  if (bytes === null || !Number.isFinite(bytes)) return "—";
  if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toFixed(1)}G`;
  return `${Math.round(bytes / 1024 ** 2)}M`;
}

function SparklineMetric({
  label,
  title,
  line,
  area,
  value,
  stroke,
}: {
  label: string;
  title: string;
  line: string;
  area: string;
  value: string;
  stroke: string;
}) {
  return (
    <div
      title={title}
      className="hidden items-center gap-1.5 rounded-md border border-border bg-card px-2 py-1 text-xs xl:flex"
    >
      <span className="text-[0.65rem] font-medium text-muted-foreground">
        {label}
      </span>
      <svg
        viewBox="0 0 64 20"
        preserveAspectRatio="none"
        aria-hidden="true"
        className="h-4 w-12 overflow-visible"
      >
        {area ? <path d={area} fill={stroke} fillOpacity={0.18} /> : null}
        {line ? (
          <path d={line} fill="none" stroke={stroke} strokeWidth={1.5} />
        ) : null}
      </svg>
      <span className="min-w-8 text-right font-mono text-[0.7rem] text-foreground tabular-nums">
        {value}
      </span>
    </div>
  );
}

interface SessionMetricsSparklinesProps {
  sessionId: string;
  enabled: boolean;
}

export function SessionMetricsSparklines({
  sessionId,
  enabled,
}: SessionMetricsSparklinesProps) {
  const query = useQuery(sessionMetricsQueryOptions(sessionId, enabled));
  const data = query.data;
  if (!enabled || !data) return null;

  const cpu = buildSparklinePaths(data.cpu, 100);
  const memMax =
    data.mem_limit_bytes > 0
      ? data.mem_limit_bytes
      : Math.max(
          1,
          ...data.mem.filter((v): v is number => typeof v === "number"),
        );
  const mem = buildSparklinePaths(data.mem, memMax);

  return (
    <div
      role="group"
      aria-label="Sandbox usage"
      className="flex items-center gap-1.5"
    >
      <SparklineMetric
        label="CPU"
        title="Share of the sandbox's CPU limit, last 5 minutes"
        line={cpu.line}
        area={cpu.area}
        value={cpu.latest !== null ? `${Math.round(cpu.latest)}%` : "—"}
        stroke="var(--primary)"
      />
      <SparklineMetric
        label="RAM"
        title="Sandbox memory in use, last 5 minutes"
        line={mem.line}
        area={mem.area}
        value={formatCompactMem(mem.latest)}
        stroke="var(--status-ready)"
      />
    </div>
  );
}
