import type { ReactNode } from "react";
import {
  KeyboardAvoidingView,
  Modal,
  Platform,
  Pressable,
  View,
} from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";

export function BottomSheet({
  close,
  children,
}: {
  close: () => void;
  children: ReactNode;
}) {
  const insets = useSafeAreaInsets();
  return (
    <Modal
      transparent
      statusBarTranslucent
      navigationBarTranslucent
      animationType="fade"
      onRequestClose={close}
    >
      <KeyboardAvoidingView
        behavior={Platform.OS === "ios" ? "padding" : undefined}
        className="flex-1 justify-end bg-black/60"
        style={{ paddingTop: insets.top }}
      >
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Dismiss"
          onPress={close}
          className="absolute inset-0"
        />
        <View
          className="max-h-[90%] rounded-t-3xl border-t border-border bg-card px-5"
          style={{ paddingBottom: Math.max(insets.bottom, 16) }}
        >
          {children}
        </View>
      </KeyboardAvoidingView>
    </Modal>
  );
}
