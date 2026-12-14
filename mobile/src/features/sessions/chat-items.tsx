import {
  AlertCircle,
  CheckCircle2,
  ChevronRight,
  Circle,
  FileCode2,
  Folder,
  ShieldAlert,
} from "lucide-react-native";
import React, { useMemo, useState } from "react";
import { Pressable, ScrollView, View } from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { StatusDot } from "@/features/projects/status";

import { AuthenticatedImage } from "./image-preview-modal";
import { MarkdownText } from "./markdown-text";
import { toolView, type ToolView } from "./tool-view";
import type {
  ChatItem,
  SessionAttachment,
  SessionToolCall,
} from "./transcript";

const OUTPUT_MAX_HEIGHT = 384;

function ToolBody({ view, flush }: { view: ToolView; flush: boolean }) {
  return (
    <View
      className={`mb-1 min-w-0 gap-2 ${flush ? "" : "ml-1 border-l border-border pl-3"}`}
    >
      {view.kind === "execute" && view.title ? (
        <View className="rounded-md bg-muted/50 px-3 py-2">
          <Text
            selectable
            className="font-mono text-[12px] leading-5 text-foreground"
          >
            <Text className="font-mono text-[12px] text-muted-foreground">
              ${" "}
            </Text>
            {view.title}
          </Text>
        </View>
      ) : null}
      {view.locations.length > 0 ? (
        <View accessibilityLabel="Files" className="flex-row flex-wrap gap-1.5">
          {view.locations.map((path) => (
            <Text
              key={path}
              selectable
              className="rounded bg-muted px-1.5 py-0.5 font-mono text-[12px] text-foreground"
            >
              {path}
            </Text>
          ))}
        </View>
      ) : null}
      {view.outputs.map((out, idx) =>
        out.type === "diff" ? (
          <View key={idx} className="gap-1.5">
            {view.outputs.length > 1 || out.newFile ? (
              <Text className="text-[12px] text-muted-foreground">
                <Text className="font-mono text-[12px] text-foreground">
                  {out.path}
                </Text>
                {out.newFile ? "  new file" : ""}
              </Text>
            ) : null}
            {out.lines.length === 0 ? (
              <Text className="text-[12px] text-muted-foreground">
                No changes.
              </Text>
            ) : (
              <ScrollView
                nestedScrollEnabled
                style={{ maxHeight: OUTPUT_MAX_HEIGHT }}
                className="rounded-lg bg-muted/40"
              >
                <ScrollView horizontal showsHorizontalScrollIndicator={false}>
                  <View className="min-w-full py-3">
                    {out.lines.map((line, li) => (
                      <View
                        key={li}
                        className={`flex-row px-3 ${
                          line.op === "add"
                            ? "bg-status-ready/15"
                            : line.op === "remove"
                              ? "bg-destructive/15"
                              : ""
                        }`}
                      >
                        <Text className="mr-2 w-2 font-mono text-[12px] leading-5 text-muted-foreground">
                          {line.op === "add"
                            ? "+"
                            : line.op === "remove"
                              ? "-"
                              : line.op === "gap"
                                ? "⋯"
                                : " "}
                        </Text>
                        <Text
                          selectable
                          className={`font-mono text-[12px] leading-5 ${
                            line.op === "gap"
                              ? "italic text-muted-foreground"
                              : "text-foreground"
                          }`}
                        >
                          {line.text}
                        </Text>
                      </View>
                    ))}
                  </View>
                </ScrollView>
              </ScrollView>
            )}
            {out.truncated ? (
              <Text className="text-[12px] text-muted-foreground">
                The diff is shortened.
              </Text>
            ) : null}
          </View>
        ) : (
          <View key={idx} className="gap-1">
            <ScrollView
              nestedScrollEnabled
              style={{ maxHeight: OUTPUT_MAX_HEIGHT }}
              className={`rounded-lg ${out.terminal ? "bg-black/40" : "bg-muted/40"}`}
              contentContainerClassName="p-3"
            >
              <Text
                selectable
                className="font-mono text-[12px] leading-5 text-foreground"
              >
                {out.text}
              </Text>
            </ScrollView>
            {out.truncated ? (
              <Text className="text-[12px] text-muted-foreground">
                The output is shortened.
              </Text>
            ) : null}
          </View>
        ),
      )}
      {view.locations.length === 0 && view.outputs.length === 0 ? (
        <Text className="text-[12px] text-muted-foreground">
          No output yet.
        </Text>
      ) : null}
    </View>
  );
}

/**
 * One line per tool call, as on the web: what it did and to what. A command
 * or a read opens to show its output; an edit shows its diff right away.
 */
function ToolCallRow({ tool }: { tool: SessionToolCall }) {
  const [open, setOpen] = useState(false);
  const view = useMemo(() => toolView(tool), [tool]);
  const hasDiff = view.outputs.some((out) => out.type === "diff");
  const running = view.status === "pending" || view.status === "in_progress";
  const failed = view.status === "failed";
  const done = view.status === "completed";
  const counts =
    view.added > 0 || view.removed > 0
      ? `, ${view.added} added, ${view.removed} removed`
      : "";

  const line = (
    <>
      {running || failed ? (
        <StatusDot
          size={6}
          color={failed ? themeColors.destructive : themeColors.statusBuilding}
          pulse={running}
        />
      ) : null}
      <Text className="shrink-0 font-sans-medium text-[13px] text-foreground/90">
        {view.kindLabel}
      </Text>
      <Text
        numberOfLines={1}
        className="shrink font-mono text-[12px] text-muted-foreground"
      >
        {view.title}
      </Text>
      {view.added > 0 || view.removed > 0 ? (
        <View className="shrink-0 flex-row gap-1.5">
          <Text className="font-mono text-[12px] text-status-ready">
            +{view.added}
          </Text>
          <Text className="font-mono text-[12px] text-destructive">
            −{view.removed}
          </Text>
        </View>
      ) : null}
      {!done ? (
        <Text
          className={`shrink-0 text-[12px] ${failed ? "text-destructive" : "text-muted-foreground"}`}
        >
          {view.statusLabel}
        </Text>
      ) : null}
    </>
  );
  const label = `${view.kindLabel} ${view.title}, ${view.statusLabel}${counts}`;

  if (hasDiff) {
    return (
      <View className="min-w-0">
        <View
          accessible
          accessibilityLabel={label}
          className="min-h-9 max-w-full flex-row items-center gap-2 self-start"
        >
          {line}
        </View>
        <ToolBody view={view} flush />
      </View>
    );
  }

  return (
    <View className="min-w-0">
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={label}
        accessibilityState={{ expanded: open }}
        onPress={() => setOpen((v) => !v)}
        hitSlop={{ top: 4, bottom: 4 }}
        className="min-h-9 max-w-full flex-row items-center gap-2 self-start active:opacity-60"
      >
        {line}
        <View style={{ transform: [{ rotate: open ? "90deg" : "0deg" }] }}>
          <ChevronRight size={13} color={themeColors.mutedForeground} />
        </View>
      </Pressable>
      {open ? <ToolBody view={view} flush={false} /> : null}
    </View>
  );
}

/** A muted, tappable label with a turning chevron, like the web's summary lines. */
function Disclosure({
  label,
  open,
  onToggle,
  leading,
}: {
  label: string;
  open: boolean;
  onToggle: () => void;
  leading?: React.ReactNode;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityState={{ expanded: open }}
      onPress={onToggle}
      hitSlop={{ top: 4, bottom: 4 }}
      className="min-h-9 max-w-full flex-row items-center gap-2 self-start active:opacity-60"
    >
      {leading}
      <Text
        numberOfLines={1}
        className="shrink font-sans-medium text-[13px] text-muted-foreground"
      >
        {label}
      </Text>
      <View style={{ transform: [{ rotate: open ? "90deg" : "0deg" }] }}>
        <ChevronRight size={13} color={themeColors.mutedForeground} />
      </View>
    </Pressable>
  );
}

function ThoughtBlock({ item }: { item: ChatItem }) {
  const [open, setOpen] = useState(false);
  return (
    <View className="min-w-0">
      <Disclosure
        label={item.streaming ? "Thinking…" : "Thought"}
        open={open}
        onToggle={() => setOpen((v) => !v)}
        leading={
          item.streaming ? (
            <StatusDot size={6} color={themeColors.mutedForeground} pulse />
          ) : null
        }
      />
      {open && item.text ? (
        <View className="mb-1 ml-1 border-l border-border pl-3">
          <MarkdownText text={item.text} muted />
        </View>
      ) : null}
    </View>
  );
}

const PLAN_STATUS: Record<string, string> = {
  completed: "done",
  in_progress: "in progress",
  pending: "to do",
};

function PlanCard({ item }: { item: ChatItem }) {
  const steps = item.plan ?? [];
  const doneCount = steps.filter((step) => step.status === "completed").length;
  const [expanded, setExpanded] = useState<boolean>();
  const open = expanded ?? doneCount < steps.length;
  return (
    <View className="min-w-0">
      <Disclosure
        label={`Plan · ${doneCount} of ${steps.length} done`}
        open={open}
        onToggle={() => setExpanded(!open)}
      />
      {open && (
        <View className="mb-1 ml-1 gap-1.5 border-l border-border py-0.5 pl-3">
          {steps.map((step, idx) => {
            const done = step.status === "completed";
            const active = step.status === "in_progress";
            return (
              <HStack
                key={idx}
                accessible
                accessibilityLabel={`${step.content}, ${PLAN_STATUS[step.status ?? "pending"] ?? "to do"}`}
                className="items-start gap-2"
              >
                <View className="h-5 justify-center">
                  {done ? (
                    <CheckCircle2 size={13} color={themeColors.statusReady} />
                  ) : active ? (
                    <View className="w-[13px] items-center">
                      <StatusDot
                        size={7}
                        color={themeColors.statusBuilding}
                        pulse
                      />
                    </View>
                  ) : (
                    <Circle size={13} color={themeColors.mutedForeground} />
                  )}
                </View>
                <Text
                  className={`flex-1 font-sans text-[13px] leading-5 ${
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
      className={
        pending
          ? "gap-3 rounded-2xl border border-status-queued/60 bg-card p-3.5"
          : "gap-1 py-1"
      }
    >
      <HStack className={`items-start ${pending ? "gap-2.5" : "gap-2"}`}>
        <ShieldAlert
          size={pending ? 17 : 14}
          color={
            pending ? themeColors.statusQueued : themeColors.mutedForeground
          }
        />
        <View className="flex-1 gap-0.5">
          <Text
            className={
              pending
                ? "font-sans-semibold text-[14px] text-foreground"
                : "font-sans-medium text-[13px] text-foreground/90"
            }
          >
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
        <Text className="pl-[22px] font-sans text-[12px] text-muted-foreground">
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
    <View className="min-w-0">
      <Pressable
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        onPress={() => setOpen(!open)}
        hitSlop={{ top: 4, bottom: 4 }}
        className="min-h-9 max-w-full flex-row items-center gap-2 self-start active:opacity-60"
      >
        <Text
          numberOfLines={1}
          className="shrink font-sans-medium text-[13px] text-muted-foreground"
        >
          {summary}
        </Text>
        <View style={{ transform: [{ rotate: open ? "90deg" : "0deg" }] }}>
          <ChevronRight size={13} color={themeColors.mutedForeground} />
        </View>
      </Pressable>
      {open ? (
        <View className="ml-1 border-l border-border pl-3">
          {tools.map((tool, index) => (
            <ToolCallRow key={index} tool={tool} />
          ))}
        </View>
      ) : null}
    </View>
  );
}

export const ChatItemRow = React.memo(function ChatItemRow({
  item,
  onMessage,
  onImagePress,
  answeringPermission,
  onReplyPermission,
}: {
  item: ChatItem;
  onMessage: (message: string) => void;
  onImagePress?: (attachment: SessionAttachment) => void;
  answeringPermission: boolean;
  onReplyPermission: (itemId: string, optionId: string) => void;
}) {
  switch (item.kind) {
    case "user":
      return (
        <View className="items-end gap-1.5">
          {item.images && item.images.length > 0 ? (
            <HStack className="max-w-[85%] flex-wrap justify-end gap-1.5">
              {item.images.map((img) => (
                <Pressable
                  key={img.id}
                  accessibilityRole="button"
                  accessibilityLabel={`View image ${img.name}`}
                  onPress={() => onImagePress?.(img)}
                  className="overflow-hidden rounded-xl border border-border active:opacity-80"
                >
                  <AuthenticatedImage
                    url={img.url}
                    accessibilityLabel={img.name}
                    style={{ width: 96, height: 96 }}
                  />
                </Pressable>
              ))}
            </HStack>
          ) : null}
          {item.references && item.references.length > 0 ? (
            <HStack className="max-w-[85%] flex-wrap justify-end gap-1">
              {item.references.map((ref) => {
                const label = ref.path.split("/").pop() || ref.path;
                return (
                  <HStack
                    key={`${ref.kind}:${ref.path}`}
                    className="items-center gap-1 rounded-lg border border-border bg-secondary px-2 py-1"
                  >
                    {ref.kind === "directory" ? (
                      <Folder size={12} color={themeColors.statusQueued} />
                    ) : (
                      <FileCode2
                        size={12}
                        color={themeColors.mutedForeground}
                      />
                    )}
                    <Text
                      numberOfLines={1}
                      className="max-w-[180px] font-mono text-[11px] text-foreground"
                    >
                      {label}
                      {ref.kind === "directory" ? "/" : ""}
                    </Text>
                  </HStack>
                );
              })}
            </HStack>
          ) : null}
          {item.text ? (
            <Pressable
              onLongPress={() => onMessage(item.text)}
              className="max-w-[85%] rounded-2xl rounded-br-sm bg-primary px-3.5 py-2.5"
            >
              <Text className="font-sans-semibold text-[14px] leading-[21px] text-primary-foreground">
                {item.text}
              </Text>
            </Pressable>
          ) : null}
        </View>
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
      return item.tool ? <ToolCallRow tool={item.tool} /> : null;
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
        <HStack accessibilityRole="alert" className="items-start gap-2 py-1">
          <View className="h-[19px] justify-center">
            <AlertCircle size={14} color={themeColors.destructive} />
          </View>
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
