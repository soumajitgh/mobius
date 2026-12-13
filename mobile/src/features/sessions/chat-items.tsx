import {
  AlertCircle,
  Brain,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Circle,
  FileEdit,
  FileText,
  Globe,
  ListTodo,
  Search,
  ShieldAlert,
  Terminal,
  Wrench,
  XCircle,
} from "lucide-react-native";
import React, { useState } from "react";
import { ActivityIndicator, Pressable, ScrollView, View } from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";

import { MarkdownText } from "./markdown-text";
import type { ChatItem, SessionToolCall } from "./transcript";

function ToolKindIcon({ kind }: { kind?: string }) {
  switch (kind) {
    case "execute":
      return <Terminal size={15} color={themeColors.mutedForeground} />;
    case "edit":
    case "delete":
    case "move":
      return <FileEdit size={15} color={themeColors.mutedForeground} />;
    case "read":
      return <FileText size={15} color={themeColors.mutedForeground} />;
    case "search":
      return <Search size={15} color={themeColors.mutedForeground} />;
    case "fetch":
      return <Globe size={15} color={themeColors.mutedForeground} />;
    default:
      return <Wrench size={15} color={themeColors.mutedForeground} />;
  }
}

function toolTitle(tool: SessionToolCall): string {
  const raw = tool.title?.trim();
  if (raw && raw.toLowerCase() !== (tool.kind ?? "").toLowerCase()) {
    return raw;
  }
  const diffPath = tool.content?.find((c) => c.type === "diff" && c.path)?.path;
  if (diffPath) return diffPath;
  if (tool.locations?.[0]) return tool.locations[0];
  return raw || tool.kind || "Tool";
}

function ToolCallCard({ tool }: { tool: SessionToolCall }) {
  const [open, setOpen] = useState(false);
  const title = toolTitle(tool);
  const hasDetails =
    (tool.content && tool.content.length > 0) ||
    (tool.locations && tool.locations.length > 0);
  const isRunning = tool.status === "in_progress" || tool.status === "pending";
  const isFailed = tool.status === "failed";
  const isDone = tool.status === "completed";

  return (
    <View className="overflow-hidden rounded-xl border border-border bg-card">
      <Pressable
        accessibilityRole="button"
        disabled={!hasDetails}
        onPress={() => setOpen((v) => !v)}
        className="min-h-11 flex-row items-center gap-2.5 px-3 py-2 active:opacity-75"
      >
        <ToolKindIcon kind={tool.kind} />
        <Text
          numberOfLines={1}
          className="flex-1 font-mono text-[12px] text-foreground"
        >
          {title}
        </Text>
        {isRunning ? (
          <ActivityIndicator size="small" color={themeColors.statusBuilding} />
        ) : isFailed ? (
          <XCircle size={15} color={themeColors.destructive} />
        ) : isDone ? (
          <Check size={15} color={themeColors.statusReady} />
        ) : null}
        {hasDetails ? (
          open ? (
            <ChevronDown size={15} color={themeColors.mutedForeground} />
          ) : (
            <ChevronRight size={15} color={themeColors.mutedForeground} />
          )
        ) : null}
      </Pressable>

      {open && hasDetails ? (
        <View className="gap-2 border-t border-border bg-background px-3 py-2.5">
          {tool.content?.map((c, idx) => {
            if (c.type === "diff") {
              return (
                <View key={idx} className="gap-1">
                  {c.path ? (
                    <Text className="font-mono text-[11px] text-muted-foreground">
                      {c.path}
                    </Text>
                  ) : null}
                  <ScrollView horizontal showsHorizontalScrollIndicator={false}>
                    <View className="gap-0.5">
                      {c.old_text ? (
                        <Text
                          selectable
                          className="bg-destructive/15 px-1.5 py-0.5 font-mono text-[11px] text-destructive"
                        >
                          - {c.old_text}
                        </Text>
                      ) : null}
                      {c.new_text ? (
                        <Text
                          selectable
                          className="bg-status-ready/15 px-1.5 py-0.5 font-mono text-[11px] text-status-ready"
                        >
                          + {c.new_text}
                        </Text>
                      ) : null}
                    </View>
                  </ScrollView>
                </View>
              );
            }
            if (!c.text) return null;
            return (
              <ScrollView
                key={idx}
                horizontal
                showsHorizontalScrollIndicator={false}
              >
                <Text
                  selectable
                  className="font-mono text-[11px] leading-[17px] text-muted-foreground"
                >
                  {c.text}
                  {c.truncated ? "\n… (output shortened)" : ""}
                </Text>
              </ScrollView>
            );
          })}
        </View>
      ) : null}
    </View>
  );
}

function ThoughtBlock({ item }: { item: ChatItem }) {
  const [open, setOpen] = useState(false);
  return (
    <View className="overflow-hidden rounded-xl border border-border/70 bg-card/50">
      <Pressable
        accessibilityRole="button"
        onPress={() => setOpen((v) => !v)}
        className="min-h-10 flex-row items-center gap-2 px-3 py-2 active:opacity-75"
      >
        <Brain size={14} color={themeColors.mutedForeground} />
        <Text className="flex-1 font-sans-medium text-[12px] text-muted-foreground">
          {item.streaming ? "Thinking…" : "Thought"}
        </Text>
        {item.streaming ? (
          <ActivityIndicator size="small" color={themeColors.mutedForeground} />
        ) : open ? (
          <ChevronDown size={14} color={themeColors.mutedForeground} />
        ) : (
          <ChevronRight size={14} color={themeColors.mutedForeground} />
        )}
      </Pressable>
      {open && item.text ? (
        <View className="border-t border-border/60 px-3 py-2.5">
          <MarkdownText text={item.text} muted />
        </View>
      ) : null}
    </View>
  );
}

function PlanCard({ item }: { item: ChatItem }) {
  const steps = item.plan ?? [];
  const doneCount = steps.filter((step) => step.status === "completed").length;
  const [expanded, setExpanded] = useState<boolean>();
  const open = expanded ?? doneCount < steps.length;
  return (
    <View className="gap-2 rounded-xl border border-border bg-card p-3">
      <Pressable
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        onPress={() => setExpanded(!open)}
        className="min-h-9 flex-row items-center gap-2"
      >
        <ListTodo size={15} color={themeColors.primary} />
        <Text className="font-sans-semibold text-[13px] text-foreground">
          Plan · {doneCount} of {steps.length} done
        </Text>
        <View className="flex-1 h-1 rounded-full bg-secondary overflow-hidden">
          <View
            className="h-full bg-primary"
            style={{
              width: `${(100 * doneCount) / Math.max(steps.length, 1)}%`,
            }}
          />
        </View>
        {open ? (
          <ChevronDown size={16} color={themeColors.mutedForeground} />
        ) : (
          <ChevronRight size={16} color={themeColors.mutedForeground} />
        )}
      </Pressable>
      {open && (
        <View className="gap-1.5">
          {steps.map((step, idx) => {
            const done = step.status === "completed";
            const active = step.status === "in_progress";
            return (
              <HStack key={idx} className="items-start gap-2">
                <View className="mt-0.5">
                  {done ? (
                    <CheckCircle2 size={14} color={themeColors.statusReady} />
                  ) : active ? (
                    <ActivityIndicator
                      size="small"
                      color={themeColors.statusBuilding}
                    />
                  ) : (
                    <Circle size={14} color={themeColors.mutedForeground} />
                  )}
                </View>
                <Text
                  className={`flex-1 font-sans text-[13px] leading-[19px] ${
                    done
                      ? "text-muted-foreground line-through"
                      : "text-foreground"
                  }`}
                >
                  {step.content}
                </Text>
              </HStack>
            );
          })}
        </View>
      )}
    </View>
  );
}

export function PermissionCard({
  item,
  answering,
  onReply,
}: {
  item: ChatItem;
  answering: boolean;
  onReply: (itemId: string, optionId: string) => void;
}) {
  const perm = item.permission;
  if (!perm) return null;
  const pending = Boolean(item.permissionPending);
  const selectedOpt = perm.options.find((o) => o.id === perm.selected);

  return (
    <View
      className={`gap-3 rounded-2xl border p-3.5 ${
        pending ? "border-status-queued/60 bg-card" : "border-border bg-card/70"
      }`}
    >
      <HStack className="items-start gap-2.5">
        <ShieldAlert
          size={17}
          color={
            pending ? themeColors.statusQueued : themeColors.mutedForeground
          }
        />
        <View className="flex-1 gap-0.5">
          <Text className="font-sans-semibold text-[14px] text-foreground">
            {item.text}
          </Text>
          {item.tool?.locations?.[0] ? (
            <Text className="font-mono text-[12px] text-muted-foreground">
              {item.tool.locations[0]}
            </Text>
          ) : null}
        </View>
      </HStack>

      {pending && item.itemId ? (
        <View className="flex-row flex-wrap gap-2">
          {perm.options.map((opt) => (
            <Pressable
              key={opt.id}
              disabled={answering}
              accessibilityRole="button"
              onPress={() => onReply(item.itemId!, opt.id)}
              className={`min-h-10 items-center justify-center rounded-xl px-3.5 py-2 active:opacity-75 ${
                opt.allows ? "bg-primary" : "border border-border bg-secondary"
              }`}
            >
              <Text
                className={`font-sans-medium text-[13px] ${
                  opt.allows ? "text-primary-foreground" : "text-foreground"
                }`}
              >
                {opt.name}
              </Text>
            </Pressable>
          ))}
        </View>
      ) : (
        <Text className="font-sans text-[12px] text-muted-foreground">
          {selectedOpt
            ? `Answered: ${selectedOpt.name}`
            : perm.cancelled
              ? "Cancelled before answered."
              : "Resolved."}
        </Text>
      )}
    </View>
  );
}

export function ToolGroup({ tools }: { tools: SessionToolCall[] }) {
  const [open, setOpen] = useState(false);
  const labels: Record<string, string> = {
    execute: "command",
    read: "read",
    edit: "edit",
    search: "search",
    fetch: "fetch",
    delete: "deletion",
    move: "move",
  };
  const counts = new Map<string, number>();
  for (const tool of tools) {
    const label = labels[tool.kind ?? ""] ?? "tool";
    counts.set(label, (counts.get(label) ?? 0) + 1);
  }
  const summary = Array.from(
    counts,
    ([label, n]) =>
      `${n} ${label}${n === 1 ? "" : label.endsWith("ch") ? "es" : "s"}`,
  ).join(" · ");
  return (
    <View className="gap-1">
      <Pressable
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        onPress={() => setOpen(!open)}
        className="flex-row min-h-11 items-center gap-2 border-b border-border px-1"
      >
        <CheckCircle2 size={15} color={themeColors.statusReady} />
        <Text
          numberOfLines={1}
          className="flex-1 font-sans-medium text-[13px] text-foreground"
        >
          {summary}
        </Text>
        {open ? (
          <ChevronDown size={15} color={themeColors.mutedForeground} />
        ) : (
          <ChevronRight size={15} color={themeColors.mutedForeground} />
        )}
      </Pressable>
      {open &&
        tools.map((tool, index) => <ToolCallCard key={index} tool={tool} />)}
    </View>
  );
}

export const ChatItemRow = React.memo(function ChatItemRow({
  item,
  onMessage,
  answeringPermission,
  onReplyPermission,
}: {
  item: ChatItem;
  onMessage: (message: string) => void;
  answeringPermission: boolean;
  onReplyPermission: (itemId: string, optionId: string) => void;
}) {
  switch (item.kind) {
    case "user":
      return (
        <Pressable
          onLongPress={() => onMessage(item.text)}
          className="items-end"
        >
          <View className="max-w-[85%] rounded-2xl rounded-br-sm border border-border bg-secondary px-3.5 py-2.5">
            <Text className="font-sans text-[14px] leading-[21px] text-foreground">
              {item.text}
            </Text>
          </View>
        </Pressable>
      );
    case "agent":
      return (
        <Pressable
          accessible={false}
          onLongPress={() => onMessage(item.text)}
          className="gap-1 px-0.5"
        >
          <MarkdownText text={item.text} />
          {item.streaming ? (
            <View className="mt-1 h-2 w-2 rounded-full bg-primary" />
          ) : null}
          {item.truncated ? (
            <Text className="font-mono text-[11px] text-muted-foreground">
              … (output shortened)
            </Text>
          ) : null}
        </Pressable>
      );
    case "thought":
      return <ThoughtBlock item={item} />;
    case "tool":
      return item.tool ? <ToolCallCard tool={item.tool} /> : null;
    case "plan":
      return <PlanCard item={item} />;
    case "permission":
      return (
        <PermissionCard
          item={item}
          answering={answeringPermission}
          onReply={onReplyPermission}
        />
      );
    case "error":
      return (
        <HStack className="items-start gap-2.5 rounded-xl border border-destructive/40 bg-destructive/10 p-3">
          <AlertCircle size={16} color={themeColors.destructive} />
          <Text
            selectable
            className="flex-1 font-sans text-[13px] leading-[19px] text-destructive"
          >
            {item.text}
          </Text>
        </HStack>
      );
    case "note":
      return (
        <View className="items-center py-1">
          <Text className="text-center font-sans text-[12px] text-muted-foreground">
            {item.text}
          </Text>
        </View>
      );
  }
});
