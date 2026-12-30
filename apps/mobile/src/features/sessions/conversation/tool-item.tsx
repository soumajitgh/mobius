import { ChevronRight } from "lucide-react-native";
import { useMemo, useState } from "react";
import { Pressable, ScrollView, View } from "react-native";

import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { StatusDot } from "@/shared/components/status";

import { toolView, type ToolView } from "./tool-view";
import type { SessionToolCall } from "./transcript";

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
export function ToolCallRow({ tool }: { tool: SessionToolCall }) {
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
