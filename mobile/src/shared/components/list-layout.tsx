import { onlineManager } from "@tanstack/react-query";
import { useFocusEffect } from "expo-router";
import { useCallback, useState, useSyncExternalStore } from "react";
import { Pressable, View } from "react-native";

import { themeColors } from "@/core/theme/tokens";
import { Text } from "@/shared/ui/text";

export function ListNotice({
  title,
  message,
  action,
  inline = false,
}: {
  title: string;
  message?: string;
  action?: { label: string; onPress: () => void };
  inline?: boolean;
}) {
  return (
    <View
      accessibilityLiveRegion="polite"
      className={
        inline
          ? "mx-4 min-h-14 flex-row items-center gap-3 border-b border-border py-1"
          : "flex-1 justify-center px-8 py-12"
      }
    >
      <View className={inline ? "flex-1 gap-0.5" : "gap-2"}>
        <Text
          className={
            inline
              ? "font-sans-medium text-[13px] text-foreground"
              : "text-center font-sans-semibold text-lg tracking-tight text-foreground"
          }
        >
          {title}
        </Text>
        {message && (
          <Text
            numberOfLines={inline ? 2 : 5}
            className={
              inline
                ? "text-xs text-muted-foreground"
                : "text-center text-sm leading-5 text-muted-foreground"
            }
          >
            {message}
          </Text>
        )}
      </View>
      {action && (
        <Pressable
          accessibilityRole="button"
          onPress={action.onPress}
          className={`min-h-11 justify-center self-center active:opacity-60 ${inline ? "px-1" : "mt-3 px-5 rounded-full bg-secondary"}`}
        >
          <Text className="font-sans-medium text-sm text-primary">
            {action.label}
          </Text>
        </Pressable>
      )}
    </View>
  );
}
const subscribeOnline = (listener: () => void) =>
  onlineManager.subscribe(listener);
const isOnline = () => onlineManager.isOnline();

// Regroup cached results after midnight, including when returning from background.
function localMidnight() {
  return new Date().setHours(0, 0, 0, 0);
}
export function useLocalDay() {
  const [day, setDay] = useState(localMidnight);
  useFocusEffect(
    useCallback(() => {
      const update = () => setDay(localMidnight());
      update();
      const timer = setInterval(update, 60_000);
      return () => clearInterval(timer);
    }, []),
  );
  return day;
}

export function useOnline() {
  return useSyncExternalStore(subscribeOnline, isOnline, isOnline);
}
export function PageGradient() {
  return (
    <View
      pointerEvents="none"
      style={{
        position: "absolute",
        left: 0,
        right: 0,
        top: 0,
        height: 126,
        backgroundImage: `linear-gradient(178deg, ${themeColors.card}, ${themeColors.background}00)`,
      }}
    />
  );
}
export function DayHeading({ title }: { title: string }) {
  return (
    <View className="flex-row items-center gap-3 px-4 pt-5 pb-1">
      <Text
        accessibilityRole="header"
        className="font-sans-medium text-[13px] text-muted-foreground"
      >
        {title}
      </Text>
      <View className="flex-1 h-px bg-border" />
    </View>
  );
}
