import { Globe, Maximize2, X } from "lucide-react-native";
import React, { useState } from "react";
import {
  ActivityIndicator,
  Image,
  Modal,
  Pressable,
  ScrollView,
  View,
  type ImageStyle,
  type StyleProp,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { Text } from "@/components/ui/text";
import type { BrowserStreamState } from "@/core/api";
import { themeColors } from "@/core/theme/tokens";

import {
  activeTab,
  pageHost,
  type BrowserAction,
  type BrowserPicture,
  type BrowserViewState,
} from "./browser-state";

/**
 * Shows a stream of browser pictures without flashing: each new picture
 * loads above the previous one, which stays until the new one has drawn.
 */
function LivePicture({
  picture,
  style,
}: {
  picture: BrowserPicture | undefined;
  style: StyleProp<ImageStyle>;
}) {
  const [loaded, setLoaded] = useState<string | undefined>(picture?.uri);
  const next = picture?.uri;
  // Forget the last picture once there is none, so it cannot flash back.
  if (!next && loaded) setLoaded(undefined);
  const shown = next ? loaded : undefined;
  return (
    <>
      {shown ? (
        <Image
          source={{ uri: shown }}
          resizeMode="contain"
          fadeDuration={0}
          style={[style, { position: "absolute" }]}
        />
      ) : null}
      {next && next !== shown ? (
        <Image
          source={{ uri: next }}
          resizeMode="contain"
          fadeDuration={0}
          onLoad={() => setLoaded(next)}
          style={[style, { position: "absolute" }]}
        />
      ) : null}
    </>
  );
}

function LiveDot({ live }: { live: boolean }) {
  return (
    <View
      className="h-2 w-2 rounded-full"
      style={{
        backgroundColor: live
          ? themeColors.statusReady
          : themeColors.mutedForeground,
      }}
    />
  );
}

const THUMB_W = 96;
const THUMB_H = 54;

/** The pop-up above the composer while the session's browser runs. */
export function BrowserDock({
  view,
  streamState,
  action,
  onOpen,
  onDismiss,
}: {
  view: BrowserViewState;
  streamState: BrowserStreamState;
  action: BrowserAction | undefined;
  onOpen: () => void;
  onDismiss: () => void;
}) {
  const tab = activeTab(view);
  const live = streamState === "connected" && view.running;
  const host = tab ? pageHost(tab.url) : "Starting the browser";
  const line = action?.live
    ? action.label
    : tab?.title || action?.label || "Watching the agent's browser";
  return (
    <View className="mx-3 mb-2 flex-row items-center gap-3 rounded-2xl border border-border bg-card p-2">
      <Pressable
        accessibilityRole="button"
        accessibilityLabel="Watch the agent's browser"
        onPress={onOpen}
        className="flex-1 flex-row items-center gap-3 active:opacity-70"
      >
        <View
          className="items-center justify-center overflow-hidden rounded-lg bg-muted"
          style={{ width: THUMB_W, height: THUMB_H }}
        >
          {view.picture ? (
            <LivePicture
              picture={view.picture}
              style={{ width: THUMB_W, height: THUMB_H }}
            />
          ) : streamState === "connecting" ? (
            <ActivityIndicator
              size="small"
              color={themeColors.mutedForeground}
            />
          ) : (
            <Globe size={18} color={themeColors.mutedForeground} />
          )}
        </View>
        <View className="flex-1 gap-0.5">
          <View className="flex-row items-center gap-1.5">
            <LiveDot live={live} />
            <Text className="font-sans-medium text-[12px] text-foreground">
              {live ? "Live" : "Browser"}
            </Text>
            <Text
              numberOfLines={1}
              className="flex-1 font-mono text-[12px] text-muted-foreground"
            >
              {host}
            </Text>
          </View>
          <Text numberOfLines={1} className="text-[13px] text-foreground">
            {line}
          </Text>
        </View>
        <Maximize2 size={16} color={themeColors.mutedForeground} />
      </Pressable>
      <Pressable
        accessibilityRole="button"
        accessibilityLabel="Hide the browser preview"
        hitSlop={8}
        onPress={onDismiss}
        className="h-9 w-9 items-center justify-center rounded-full active:opacity-70"
      >
        <X size={16} color={themeColors.mutedForeground} />
      </Pressable>
    </View>
  );
}

/** The agent's browser at full size. It is view-only. */
export function BrowserViewer({
  open,
  view,
  streamState,
  action,
  onClose,
}: {
  open: boolean;
  view: BrowserViewState;
  streamState: BrowserStreamState;
  action: BrowserAction | undefined;
  onClose: () => void;
}) {
  const tab = activeTab(view);
  const live = streamState === "connected" && view.running;
  const picture = view.picture;
  const ratio =
    picture && picture.width > 0 && picture.height > 0
      ? picture.width / picture.height
      : 16 / 9;
  let status: string;
  if (view.ended || (!view.running && streamState !== "connecting")) {
    status = "The browser stopped.";
  } else if (streamState === "reconnecting") {
    status = "Reconnecting…";
  } else {
    status = "";
  }
  return (
    <Modal
      visible={open}
      transparent
      statusBarTranslucent
      navigationBarTranslucent
      animationType="fade"
      onRequestClose={onClose}
    >
      <SafeAreaView
        edges={["top", "bottom", "left", "right"]}
        className="flex-1 bg-black/95"
      >
        <View className="min-h-14 flex-row items-center gap-3 px-4">
          <View className="flex-1">
            <View className="flex-row items-center gap-1.5">
              <LiveDot live={live} />
              <Text
                numberOfLines={1}
                className="flex-1 font-mono text-[12px] text-muted-foreground"
              >
                {tab ? pageHost(tab.url) : "Browser"}
              </Text>
            </View>
            <Text
              numberOfLines={1}
              className="font-sans-medium text-[15px] text-foreground"
            >
              {tab?.title || tab?.url || "Waiting for a page"}
            </Text>
          </View>
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Close the browser view"
            onPress={onClose}
            className="h-11 w-11 items-center justify-center rounded-full bg-white/10 active:opacity-70"
          >
            <X size={20} color={themeColors.foreground} />
          </Pressable>
        </View>
        <View className="flex-1 items-center justify-center px-2">
          <View
            className="w-full items-center justify-center overflow-hidden rounded-lg bg-muted"
            style={{ aspectRatio: ratio, maxHeight: "100%" }}
          >
            {picture ? (
              <LivePicture
                picture={picture}
                style={{ width: "100%", height: "100%" }}
              />
            ) : (
              <ActivityIndicator color={themeColors.mutedForeground} />
            )}
          </View>
          {status ? (
            <Text className="mt-3 text-[13px] text-muted-foreground">
              {status}
            </Text>
          ) : null}
        </View>
        <View className="gap-2 px-4 pb-3 pt-2">
          {action ? (
            <Text className="text-[13px] text-foreground">
              {action.live ? action.label : `Last: ${action.label}`}
            </Text>
          ) : null}
          {view.tabs.length > 1 ? (
            <ScrollView horizontal showsHorizontalScrollIndicator={false}>
              <View className="flex-row gap-2">
                {view.tabs.map((t) => (
                  <View
                    key={t.id}
                    className={`max-w-48 rounded-full border px-3 py-1.5 ${
                      t.id === view.active
                        ? "border-primary bg-primary/10"
                        : "border-border"
                    }`}
                  >
                    <Text
                      numberOfLines={1}
                      className="text-[12px] text-foreground"
                    >
                      {t.title || pageHost(t.url)}
                    </Text>
                  </View>
                ))}
              </View>
            </ScrollView>
          ) : null}
          <Text className="text-[12px] text-muted-foreground">
            {
              "The view follows the agent's active tab. You cannot click or type here."
            }
          </Text>
        </View>
      </SafeAreaView>
    </Modal>
  );
}
