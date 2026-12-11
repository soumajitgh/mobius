import { themeColors } from "@/core/theme/tokens";

export type UsageLevel = "ok" | "warning" | "critical";

export function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0;
  return Math.min(100, Math.max(0, value));
}

export function sharePercent(part: number, whole: number): number {
  if (!Number.isFinite(part) || !Number.isFinite(whole) || whole <= 0) {
    return 0;
  }
  return clampPercent((100 * part) / whole);
}

export function usageLevel(percent: number): UsageLevel {
  const clamped = clampPercent(percent);
  if (clamped >= 95) return "critical";
  if (clamped >= 80) return "warning";
  return "ok";
}

export function usageColor(level: UsageLevel): string {
  switch (level) {
    case "critical":
      return themeColors.destructive;
    case "warning":
      return themeColors.statusQueued;
    default:
      return themeColors.statusReady;
  }
}

export function formatNumber(v: number): string {
  if (!Number.isFinite(v)) return "0";
  if (v < 10) {
    return (Math.round(v * 10) / 10).toFixed(1);
  }
  return String(Math.round(v));
}

export function formatPercent(v: number | null | undefined): string {
  if (v == null || !Number.isFinite(v)) return "—";
  return `${formatNumber(v)}%`;
}

const BYTE_UNITS = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"] as const;

export function splitBytes(bytes: number): { value: string; unit: string } {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return { value: "0", unit: "B" };
  }
  let v = bytes;
  let unitIdx = 0;
  while (v >= 1024 && unitIdx < BYTE_UNITS.length - 1) {
    v /= 1024;
    unitIdx++;
  }
  return {
    value: unitIdx === 0 ? String(Math.round(v)) : formatNumber(v),
    unit: BYTE_UNITS[unitIdx],
  };
}

export function formatBytes(bytes: number | null | undefined): string {
  if (bytes == null || !Number.isFinite(bytes)) return "—";
  const { value, unit } = splitBytes(bytes);
  return `${value} ${unit}`;
}

export function formatRate(bytesPerSec: number): string {
  return `${formatBytes(Math.max(0, bytesPerSec))}/s`;
}

export function formatUptime(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds));
  const days = Math.floor(total / 86_400);
  const hours = Math.floor((total % 86_400) / 3_600);
  const minutes = Math.floor((total % 3_600) / 60);
  const secs = total % 60;

  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  if (minutes > 0) return `${minutes}m ${secs}s`;
  return `${secs}s`;
}

export function formatSampleTime(iso?: string): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (!Number.isFinite(date.getTime())) return "";
  return date.toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

export function formatAxisTime(ms: number, spanMs: number): string {
  const date = new Date(ms);
  if (spanMs >= 48 * 3_600_000) {
    return date.toLocaleDateString([], { month: "short", day: "numeric" });
  }
  return date.toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
  });
}
