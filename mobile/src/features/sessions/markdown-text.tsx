import React, { useMemo } from "react";
import { ScrollView, View } from "react-native";

import { Text } from "@/components/ui/text";

type Block =
  | { type: "code"; lang: string; content: string }
  | { type: "heading"; level: number; text: string }
  | { type: "quote"; text: string }
  | { type: "list"; items: { marker: string; text: string }[] }
  | { type: "paragraph"; text: string };

function parseMarkdownBlocks(raw: string): Block[] {
  const lines = raw.replace(/\r\n/g, "\n").split("\n");
  const blocks: Block[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i] ?? "";

    // Fenced code block (handles unclosed fences gracefully while streaming).
    const fence = line.match(/^```([\w.+-]*)\s*$/);
    if (fence) {
      const lang = fence[1] ?? "";
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !(lines[i] ?? "").match(/^```\s*$/)) {
        codeLines.push(lines[i] ?? "");
        i++;
      }
      if (i < lines.length) i++;
      blocks.push({ type: "code", lang, content: codeLines.join("\n") });
      continue;
    }

    if (line.trim() === "") {
      i++;
      continue;
    }

    const heading = line.match(/^(#{1,3})\s+(.+)$/);
    if (heading) {
      blocks.push({
        type: "heading",
        level: heading[1].length,
        text: heading[2].trim(),
      });
      i++;
      continue;
    }

    if (line.startsWith("> ")) {
      const quoteLines: string[] = [];
      while (i < lines.length && (lines[i] ?? "").startsWith("> ")) {
        quoteLines.push((lines[i] ?? "").slice(2));
        i++;
      }
      blocks.push({ type: "quote", text: quoteLines.join("\n") });
      continue;
    }

    if (/^\s*(?:[-*+]|\d+\.)\s+/.test(line)) {
      const items: { marker: string; text: string }[] = [];
      while (i < lines.length) {
        const m = (lines[i] ?? "").match(/^\s*([-*+]|\d+\.)\s+(.+)$/);
        if (!m) break;
        items.push({
          marker: m[1] === "-" || m[1] === "*" || m[1] === "+" ? "•" : m[1],
          text: m[2],
        });
        i++;
      }
      blocks.push({ type: "list", items });
      continue;
    }

    const paraLines: string[] = [];
    while (i < lines.length) {
      const cur = lines[i] ?? "";
      if (
        cur.trim() === "" ||
        cur.startsWith("```") ||
        cur.startsWith("> ") ||
        /^#{1,3}\s+/.test(cur) ||
        /^\s*(?:[-*+]|\d+\.)\s+/.test(cur)
      ) {
        break;
      }
      paraLines.push(cur);
      i++;
    }
    if (paraLines.length > 0) {
      blocks.push({ type: "paragraph", text: paraLines.join("\n") });
    }
  }

  return blocks;
}

const INLINE_PATTERN = /(`[^`\n]+`|\*\*[^*\n]+\*\*|\*[^*\n]+\*)/g;

function InlineText({ text, className }: { text: string; className?: string }) {
  const parts = text.split(INLINE_PATTERN);
  return (
    <Text selectable className={className}>
      {parts.map((part, idx) => {
        if (!part) return null;
        if (part.startsWith("`") && part.endsWith("`") && part.length > 2) {
          return (
            <Text
              key={idx}
              className="bg-secondary font-mono text-[13px] text-primary"
            >
              {` ${part.slice(1, -1)} `}
            </Text>
          );
        }
        if (part.startsWith("**") && part.endsWith("**") && part.length > 4) {
          return (
            <Text key={idx} className="font-sans-semibold text-foreground">
              {part.slice(2, -2)}
            </Text>
          );
        }
        if (part.startsWith("*") && part.endsWith("*") && part.length > 2) {
          return (
            <Text key={idx} className="italic">
              {part.slice(1, -1)}
            </Text>
          );
        }
        return part;
      })}
    </Text>
  );
}

export function MarkdownText({
  text,
  muted = false,
}: {
  text: string;
  muted?: boolean;
}) {
  const blocks = useMemo(() => parseMarkdownBlocks(text), [text]);
  const textTone = muted ? "text-muted-foreground" : "text-foreground";

  return (
    <View className="gap-2.5">
      {blocks.map((block, idx) => {
        switch (block.type) {
          case "code":
            return (
              <View
                key={idx}
                className="overflow-hidden rounded-xl border border-border bg-background"
              >
                {block.lang ? (
                  <View className="border-b border-border bg-card px-3 py-1.5">
                    <Text className="font-mono text-[11px] uppercase tracking-wider text-muted-foreground">
                      {block.lang}
                    </Text>
                  </View>
                ) : null}
                <ScrollView
                  horizontal
                  showsHorizontalScrollIndicator={false}
                  contentContainerStyle={{ padding: 12 }}
                >
                  <Text
                    selectable
                    className="font-mono text-[12px] leading-[18px] text-foreground"
                  >
                    {block.content}
                  </Text>
                </ScrollView>
              </View>
            );
          case "heading":
            return (
              <InlineText
                key={idx}
                text={block.text}
                className={
                  block.level === 1
                    ? "font-sans-semibold text-[17px] leading-6 text-foreground"
                    : block.level === 2
                      ? "font-sans-semibold text-[15px] leading-6 text-foreground"
                      : "font-sans-medium text-[14px] leading-5 text-foreground"
                }
              />
            );
          case "quote":
            return (
              <View key={idx} className="border-l-2 border-primary/50 pl-3">
                <InlineText
                  text={block.text}
                  className="font-sans text-[14px] leading-[21px] text-muted-foreground"
                />
              </View>
            );
          case "list":
            return (
              <View key={idx} className="gap-1.5 pl-1">
                {block.items.map((item, j) => (
                  <View key={j} className="flex-row items-start gap-2">
                    <Text className="font-mono text-[13px] leading-[21px] text-muted-foreground">
                      {item.marker}
                    </Text>
                    <View className="flex-1">
                      <InlineText
                        text={item.text}
                        className={`font-sans text-[14px] leading-[21px] ${textTone}`}
                      />
                    </View>
                  </View>
                ))}
              </View>
            );
          case "paragraph":
            return (
              <InlineText
                key={idx}
                text={block.text}
                className={`font-sans text-[14px] leading-[21px] ${textTone}`}
              />
            );
        }
      })}
    </View>
  );
}
