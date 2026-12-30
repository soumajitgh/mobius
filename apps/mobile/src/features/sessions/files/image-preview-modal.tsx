import { ImageOff, X } from "lucide-react-native";
import { useEffect, useState } from "react";
import {
  ActivityIndicator,
  Image,
  Modal,
  Pressable,
  View,
  type ImageStyle,
  type StyleProp,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { Text } from "@/shared/ui/text";
import { useApiClient } from "@/core/providers/api-provider";

import { themeColors } from "@/core/theme/tokens";

import type { SessionAttachment } from "../conversation/transcript";

function resolveAttachmentUrl(
  baseUrl: string,
  relativeOrAbsolute: string,
): string {
  if (/^https?:\/\//i.test(relativeOrAbsolute)) {
    return relativeOrAbsolute;
  }
  const cleanBase = baseUrl.replace(/\/+$/, "");
  const cleanPath = relativeOrAbsolute.startsWith("/")
    ? relativeOrAbsolute
    : `/${relativeOrAbsolute}`;
  return `${cleanBase}${cleanPath}`;
}

/**
 * Renders a session image attachment authenticated with the current Bearer
 * token, automatically refreshing the token once if the first load fails.
 */
export function AuthenticatedImage({
  url,
  style,
  resizeMode = "cover",
  accessibilityLabel,
}: {
  url: string;
  style?: StyleProp<ImageStyle>;
  resizeMode?: "cover" | "contain";
  accessibilityLabel?: string;
}) {
  const api = useApiClient();
  const [loadState, setLoadState] = useState<{
    url: string;
    token: string | null;
    retried: boolean;
    failed: boolean;
  }>({ url, token: null, retried: false, failed: false });

  useEffect(() => {
    let mounted = true;
    void api.getAccessToken(false).then((t) => {
      if (mounted) {
        setLoadState({ url, token: t, retried: false, failed: false });
      }
    });
    return () => {
      mounted = false;
    };
  }, [api, url]);

  const activeState =
    loadState.url === url
      ? loadState
      : { url, token: null, retried: false, failed: false };
  const fullUrl = resolveAttachmentUrl(api.baseUrl, url);

  if (activeState.failed) {
    return (
      <View
        style={style}
        className="items-center justify-center bg-secondary/70"
      >
        <ImageOff size={18} color={themeColors.mutedForeground} />
      </View>
    );
  }

  if (!activeState.token) {
    return (
      <View
        style={style}
        className="items-center justify-center bg-secondary/40"
      >
        <ActivityIndicator size="small" color={themeColors.mutedForeground} />
      </View>
    );
  }

  return (
    <Image
      accessibilityLabel={accessibilityLabel}
      source={{
        uri: fullUrl,
        headers: { Authorization: `Bearer ${activeState.token}` },
      }}
      resizeMode={resizeMode}
      style={style}
      onError={() => {
        if (!activeState.retried) {
          void api.getAccessToken(true).then((fresh) => {
            if (fresh && fresh !== activeState.token) {
              setLoadState({
                url,
                token: fresh,
                retried: true,
                failed: false,
              });
            } else {
              setLoadState({
                url,
                token: activeState.token,
                retried: true,
                failed: true,
              });
            }
          });
        } else {
          setLoadState((prev) => ({ ...prev, failed: true }));
        }
      }}
    />
  );
}

export function ImagePreviewModal({
  attachment,
  onClose,
}: {
  attachment: SessionAttachment | null;
  onClose: () => void;
}) {
  if (!attachment) return null;

  return (
    <Modal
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
        <View className="min-h-14 flex-row items-center justify-between px-4">
          <View className="flex-1 pr-3">
            <Text
              numberOfLines={1}
              className="font-mono-medium text-[14px] text-foreground"
            >
              {attachment.name}
            </Text>
            {attachment.width > 0 && attachment.height > 0 ? (
              <Text className="font-mono text-[12px] text-muted-foreground">
                {attachment.width} × {attachment.height}
              </Text>
            ) : null}
          </View>
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Close image preview"
            onPress={onClose}
            className="h-11 w-11 items-center justify-center rounded-full bg-white/10 active:opacity-70"
          >
            <X size={20} color={themeColors.foreground} />
          </Pressable>
        </View>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Dismiss image preview"
          onPress={onClose}
          className="flex-1 items-center justify-center px-3 pb-4"
        >
          <AuthenticatedImage
            url={attachment.url}
            resizeMode="contain"
            accessibilityLabel={attachment.name}
            style={{ width: "100%", height: "100%" }}
          />
        </Pressable>
      </SafeAreaView>
    </Modal>
  );
}
