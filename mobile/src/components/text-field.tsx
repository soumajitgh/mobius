import { useState } from "react";
import { TextInput, View, type TextInputProps } from "react-native";

import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";

/**
 * Labelled input on the raised card surface, outlined in coral while focused
 * and in red when the server rejects its value.
 */
export function Field({
  label,
  mono = false,
  minHeight,
  hint,
  error,
  ...input
}: {
  label: string;
  mono?: boolean;
  minHeight?: number;
  hint?: string;
  error?: string;
} & TextInputProps) {
  const [focused, setFocused] = useState(false);
  const borderColor = error
    ? themeColors.destructive
    : focused
      ? themeColors.primary
      : themeColors.border;
  return (
    <View className="gap-1.5">
      <Text className="font-sans-medium text-[13px] text-muted-foreground">
        {label}
      </Text>
      <TextInput
        {...input}
        accessibilityLabel={label}
        accessibilityHint={error ?? hint}
        placeholderTextColor={themeColors.mutedForeground}
        onFocus={(event) => {
          setFocused(true);
          input.onFocus?.(event);
        }}
        onBlur={(event) => {
          setFocused(false);
          input.onBlur?.(event);
        }}
        style={{ minHeight: minHeight ?? 48, borderColor }}
        className={`rounded-xl border bg-card px-3.5 py-3 text-[15px] leading-5 text-foreground ${
          mono ? "font-mono" : "font-sans"
        }`}
      />
      {error ? (
        <Text
          accessibilityLiveRegion="polite"
          className="text-[13px] leading-5 text-destructive"
        >
          {error}
        </Text>
      ) : (
        hint && (
          <Text className="text-[13px] leading-5 text-muted-foreground">
            {hint}
          </Text>
        )
      )}
    </View>
  );
}
