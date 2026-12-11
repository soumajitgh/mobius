import * as Haptics from "expo-haptics";
import type { LucideIcon } from "lucide-react-native";
import React from "react";
import { Pressable } from "react-native";

import { Box } from "@/components/ui/box";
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
      className={`h-1.5 rounded-full bg-secondary ${className ?? ""}`}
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
    <Card size="sm" className={`gap-3 p-4 ${className ?? ""}`}>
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
    <Card size="sm" className="flex-1 gap-2.5 p-3.5">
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
          <Text className="font-sans-semibold text-2xl tracking-tight text-foreground tabular-nums">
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

/* ─── SegmentedControl ──────────────────────────────────────────────────────
   shadcn Tabs list look: muted track, raised active trigger. */
export type SegmentOption<T extends string> = {
  id: T;
  label: string;
  count?: number;
  accessibilityLabel?: string;
};

export function SegmentedControl<T extends string>({
  options,
  value,
  onChange,
  hapticsEnabled,
  mono = false,
}: {
  options: readonly SegmentOption<T>[];
  value: T;
  onChange: (next: T) => void;
  hapticsEnabled: boolean;
  mono?: boolean;
}) {
  return (
    <HStack
      accessibilityRole="tablist"
      className="rounded-lg border border-border/60 bg-secondary/60 p-[3px]"
    >
      {options.map((opt) => {
        const active = opt.id === value;
        return (
          <Pressable
            key={opt.id}
            accessibilityRole="tab"
            accessibilityState={{ selected: active }}
            accessibilityLabel={opt.accessibilityLabel ?? opt.label}
            onPress={() => {
              if (active) return;
              if (hapticsEnabled) {
                void Haptics.selectionAsync().catch(() => undefined);
              }
              onChange(opt.id);
            }}
            className={`h-8 flex-1 flex-row items-center justify-center gap-1.5 rounded-md ${
              active
                ? "border border-border bg-background shadow-sm"
                : "border border-transparent active:opacity-70"
            }`}
          >
            <Text
              className={`text-xs ${mono ? "font-mono-medium" : "font-sans-medium"} ${
                active ? "text-foreground" : "text-muted-foreground"
              }`}
            >
              {opt.label}
            </Text>
            {opt.count != null ? (
              <Box
                className={`min-w-[18px] items-center rounded-full px-1.5 py-[1px] ${
                  active ? "bg-secondary" : "bg-secondary/70"
                }`}
              >
                <Text
                  className={`font-mono-medium text-[10px] ${
                    active ? "text-foreground" : "text-muted-foreground"
                  }`}
                >
                  {opt.count}
                </Text>
              </Box>
            ) : null}
          </Pressable>
        );
      })}
    </HStack>
  );
}

/* ─── StatusBadge ───────────────────────────────────────────────────────────
   Outline badge with a colored dot (shadcn badge variant="outline"). */
export function StatusBadge({
  label,
  color,
  accessibilityLabel,
}: {
  label: string;
  color: string;
  accessibilityLabel?: string;
}) {
  return (
    <HStack
      accessibilityLabel={accessibilityLabel ?? label}
      className="items-center gap-1.5 self-start rounded-full border border-border bg-card px-2 py-0.5"
    >
      <Box
        className="h-1.5 w-1.5 rounded-full"
        style={{ backgroundColor: color }}
      />
      <Text className="font-sans-medium text-[11px] text-foreground">
        {label}
      </Text>
    </HStack>
  );
}

/* ─── IconButton ────────────────────────────────────────────────────────────
   shadcn Button variant="outline" size="icon". */
export function IconButton({
  icon: Icon,
  onPress,
  accessibilityLabel,
  size = 36,
}: {
  icon: LucideIcon;
  onPress: () => void;
  accessibilityLabel: string;
  size?: number;
}) {
  return (
    <Pressable
      onPress={onPress}
      accessibilityRole="button"
      accessibilityLabel={accessibilityLabel}
      className="items-center justify-center rounded-lg border border-border bg-card active:bg-secondary"
      style={{ width: size, height: size }}
    >
      <Icon size={15} strokeWidth={2} color={themeColors.foreground} />
    </Pressable>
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
    <VStack className="min-w-0 flex-1 gap-1 rounded-lg border border-border/70 bg-background/40 px-3 py-2.5">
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
