import type { LucideIcon } from "lucide-react-native";
import React from "react";

import { Card } from "@/components/ui/card";
import { HStack } from "@/components/ui/hstack";
import { Progress, ProgressFilledTrack } from "@/components/ui/progress";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

import { clampPercent, usageColor, usageLevel } from "./format";

/* ─── UsageBar ──────────────────────────────────────────────────────────────
   gluestack Progress tinted by usage level (ok / warning / critical). */
export function UsageBar({
  percent,
  color,
  className,
}: {
  percent: number;
  color?: string;
  className?: string;
}) {
  const value = clampPercent(percent);
  return (
    <Progress
      value={value}
      className={`h-1 rounded-full bg-secondary ${className ?? ""}`}
    >
      <ProgressFilledTrack
        className="rounded-full"
        style={{ backgroundColor: color ?? usageColor(usageLevel(value)) }}
      />
    </Progress>
  );
}

/* ─── SectionCard ───────────────────────────────────────────────────────────
   shadcn-style Card with title, description and optional trailing action. */
export function SectionCard({
  title,
  description,
  action,
  children,
  className,
}: {
  title: string;
  description?: string;
  action?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <Card size="sm" className={`gap-2.5 ${className ?? ""}`}>
      <HStack className="items-start justify-between gap-3">
        <VStack className="min-w-0 flex-1 gap-0.5">
          <Text className="font-sans-semibold text-[15px] text-foreground">
            {title}
          </Text>
          {description ? (
            <Text className="text-xs text-muted-foreground" numberOfLines={1}>
              {description}
            </Text>
          ) : null}
        </VStack>
        {action}
      </HStack>
      {children}
    </Card>
  );
}

/* ─── StatCard ──────────────────────────────────────────────────────────────
   Compact KPI tile: label + icon, large value with unit, hint, usage bar. */
export function StatCard({
  label,
  icon: Icon,
  value,
  unit,
  hint,
  percent,
  barColor,
  footer,
}: {
  label: string;
  icon: LucideIcon;
  value: string;
  unit?: string;
  hint?: string;
  percent?: number | null;
  barColor?: string;
  footer?: string;
}) {
  return (
    <Card size="sm" className="flex-1 gap-1.5 py-2.5">
      <HStack className="items-center justify-between">
        <Text className="font-sans-medium text-xs text-muted-foreground">
          {label}
        </Text>
        <Icon
          size={14}
          strokeWidth={1.75}
          color={themeColors.mutedForeground}
        />
      </HStack>

      <VStack className="gap-0.5">
        <HStack className="items-baseline gap-1">
          <Text className="font-sans-semibold text-xl tracking-tight text-foreground tabular-nums">
            {value}
          </Text>
          {unit ? (
            <Text className="font-sans-medium text-xs text-muted-foreground">
              {unit}
            </Text>
          ) : null}
        </HStack>
        {hint ? (
          <Text
            className="text-[11px] text-muted-foreground tabular-nums"
            numberOfLines={1}
          >
            {hint}
          </Text>
        ) : null}
      </VStack>

      {percent != null ? <UsageBar percent={percent} color={barColor} /> : null}
      {footer ? (
        <Text
          className="font-mono text-[10px] text-muted-foreground"
          numberOfLines={1}
        >
          {footer}
        </Text>
      ) : null}
    </Card>
  );
}

/* ─── KeyValue ──────────────────────────────────────────────────────────────
   Small labelled readout used in the sandbox inspector detail grid. */
export function KeyValue({
  label,
  value,
  icon: Icon,
}: {
  label: string;
  value: string;
  icon?: LucideIcon;
}) {
  return (
    <VStack className="min-w-0 flex-1 gap-0.5 py-1">
      <HStack className="items-center gap-1.5">
        {Icon ? (
          <Icon
            size={12}
            strokeWidth={1.75}
            color={themeColors.mutedForeground}
          />
        ) : null}
        <Text className="text-[11px] text-muted-foreground">{label}</Text>
      </HStack>
      <Text
        className="font-mono-medium text-xs text-foreground"
        numberOfLines={1}
      >
        {value}
      </Text>
    </VStack>
  );
}
