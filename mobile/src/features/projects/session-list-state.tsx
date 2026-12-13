import { Pressable, View } from "react-native";

import { Text } from "@/components/ui/text";

export function SessionNotice({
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
