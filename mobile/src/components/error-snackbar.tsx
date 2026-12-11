import { AlertCircle, RefreshCw, X } from "lucide-react-native";
import React from "react";
import { Pressable, View } from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";

type ErrorSnackbarProps = {
  message: string | null;
  onRetry?: () => void;
  onDismiss?: () => void;
};

/**
 * Floating bottom red error snackbar with safe horizontal inset so text and
 * action buttons never clip along the X axis.
 */
export function ErrorSnackbar({
  message,
  onRetry,
  onDismiss,
}: ErrorSnackbarProps) {
  if (!message) return null;

  return (
    <View
      pointerEvents="box-none"
      style={{
        position: "absolute",
        left: 12,
        right: 12,
        bottom: 12,
      }}
    >
      <HStack
        className="items-center gap-2.5 rounded-xl px-3.5 py-2.5"
        style={{
          backgroundColor: "#b91c1c",
          borderWidth: 1,
          borderColor: "#ef4444",
          shadowColor: "#000000",
          shadowOpacity: 0.35,
          shadowRadius: 10,
          shadowOffset: { width: 0, height: 4 },
          elevation: 6,
        }}
      >
        <AlertCircle size={16} strokeWidth={2} color="#ffffff" />
        <Text
          className="flex-1 shrink font-sans-medium text-xs text-white"
          numberOfLines={2}
        >
          {message}
        </Text>
        {onRetry ? (
          <Pressable
            onPress={onRetry}
            accessibilityLabel="Retry"
            hitSlop={8}
            className="rounded-lg bg-white/15 px-2.5 py-1 active:opacity-75"
          >
            <RefreshCw size={13} strokeWidth={2.2} color="#ffffff" />
          </Pressable>
        ) : null}
        {onDismiss ? (
          <Pressable
            onPress={onDismiss}
            accessibilityLabel="Dismiss error"
            hitSlop={8}
            className="p-1 active:opacity-75"
          >
            <X size={14} strokeWidth={2.2} color="#ffffff" />
          </Pressable>
        ) : null}
      </HStack>
    </View>
  );
}
