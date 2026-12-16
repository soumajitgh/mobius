import { ArrowDown, RotateCw } from "lucide-react-native";

import { ActivityIndicator, FlatList, Pressable, View } from "react-native";

import { SessionWelcome } from "../components/session-controls";

import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";

import { ChatItemRow, ToolGroup } from "./chat-items";
import type { useTimeline } from "./use-timeline";

import type { Session, SessionAttachment } from "./transcript";
type Props = {
  session: Session;
  restarting: boolean;
  onRestart: () => void;
  timeline: ReturnType<typeof useTimeline>;
  setMessage: (value: string) => void;
  setPreviewImage: (image: SessionAttachment) => void;
  answering: boolean;
  handleReplyPermission: (item: string, option: string) => void;
  loadingInitial: boolean;
  ready: boolean;
  appendDraft: (text: string) => void;
};
export function Timeline({
  session,
  restarting,
  onRestart,
  timeline,
  setMessage,
  setPreviewImage,
  answering,
  handleReplyPermission,
  loadingInitial,
  ready,
  appendDraft,
}: Props) {
  const {
    listRef,
    inverted,
    displayedRows,
    lastRead,
    setLastRead,
    itemCount,
    jumpToLatest,
    searchOpen,
    hasQuery,
  } = timeline;
  return (
    <>
      {session.lifecycle === "starting" ? (
        <HStack className="items-center gap-2.5 border-b border-border bg-card px-4 py-2.5">
          <ActivityIndicator size="small" color={themeColors.statusQueued} />
          <Text className="flex-1 font-sans text-[13px] text-muted-foreground">
            Preparing workspace and starting harness…
          </Text>
        </HStack>
      ) : session.lifecycle === "failed" ? (
        <HStack className="items-center justify-between gap-3 border-b border-destructive/30 bg-destructive/10 px-4 py-2.5">
          <Text
            numberOfLines={2}
            className="flex-1 font-sans text-[12px] text-destructive"
          >
            {session.last_error || "The session failed to start."}
          </Text>
          <Pressable
            accessibilityRole="button"
            disabled={restarting}
            onPress={() => onRestart()}
            className="flex-row items-center gap-1.5 rounded-lg bg-destructive px-3 py-1.5 active:opacity-80"
          >
            <RotateCw size={13} color={themeColors.foreground} />
            <Text className="font-sans-medium text-[12px] text-foreground">
              Restart
            </Text>
          </Pressable>
        </HStack>
      ) : null}

      <FlatList
        ref={listRef}
        key={inverted ? "timeline" : "results"}
        inverted={inverted}
        data={displayedRows}
        maintainVisibleContentPosition={
          inverted
            ? { minIndexForVisible: 0, autoscrollToTopThreshold: 48 }
            : undefined
        }
        keyboardShouldPersistTaps="handled"
        keyExtractor={(item) => item.id}
        contentContainerStyle={{
          padding: 14,
          gap: 8,
          flexGrow: 1,
        }}
        keyboardDismissMode="interactive"
        onScroll={(ev) => {
          if (!inverted) return;
          const nearLatest = ev.nativeEvent.contentOffset.y < 48;
          setLastRead((prev) => (nearLatest ? null : (prev ?? itemCount)));
        }}
        scrollEventThrottle={16}
        renderItem={({ item }) =>
          item.kind === "group" ? (
            <ToolGroup tools={item.tools} />
          ) : (
            <ChatItemRow
              onMessage={setMessage}
              onImagePress={setPreviewImage}
              item={item}
              answeringPermission={answering}
              onReplyPermission={handleReplyPermission}
            />
          )
        }
        ListEmptyComponent={
          hasQuery ? (
            <Text className="text-center py-6 text-muted-foreground">
              No matches
            </Text>
          ) : loadingInitial ? (
            <View className="flex-1 items-center justify-center">
              <ActivityIndicator color={themeColors.primary} />
            </View>
          ) : (
            <SessionWelcome
              branch={session.branch}
              ready={ready}
              onChoose={appendDraft}
            />
          )
        }
      />

      {lastRead !== null && !searchOpen && (
        <Pressable
          accessibilityRole="button"
          onPress={jumpToLatest}
          className="flex-row items-center justify-center self-center gap-2 px-4 rounded-full min-h-11 bg-secondary"
        >
          <ArrowDown size={14} color={themeColors.primary} />
          <Text className="text-sm text-primary">
            {itemCount > lastRead ? `${itemCount - lastRead} new · ` : ""}
            Latest
          </Text>
        </Pressable>
      )}
    </>
  );
}
