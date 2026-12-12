import { Search, X } from "lucide-react-native";
import React from "react";
import { ActivityIndicator, Pressable } from "react-native";

import { Input, InputField, InputIcon, InputSlot } from "@/components/ui/input";
import { themeColors } from "@/core/theme/tokens";

/**
 * Search box on the gluestack Input: a leading magnifier, a spinner while
 * results load and a clear button once there is text.
 */
export function SearchField({
  value,
  onChangeText,
  placeholder,
  busy = false,
  autoFocus = false,
}: {
  value: string;
  onChangeText: (text: string) => void;
  placeholder: string;
  busy?: boolean;
  autoFocus?: boolean;
}) {
  return (
    <Input className="h-11 flex-1 rounded-xl border-0 bg-card px-3 shadow-none dark:bg-card">
      <InputSlot>
        <InputIcon as={Search} size={15} color={themeColors.mutedForeground} />
      </InputSlot>
      <InputField
        autoFocus={autoFocus}
        value={value}
        onChangeText={onChangeText}
        placeholder={placeholder}
        placeholderTextColor={themeColors.mutedForeground}
        autoCapitalize="none"
        autoCorrect={false}
        returnKeyType="search"
        accessibilityLabel={placeholder}
        maxLength={200}
        className="font-sans text-sm"
      />
      {busy ? (
        <InputSlot>
          <ActivityIndicator size="small" color={themeColors.mutedForeground} />
        </InputSlot>
      ) : value ? (
        <InputSlot>
          <Pressable
            onPress={() => onChangeText("")}
            accessibilityRole="button"
            accessibilityLabel="Clear search"
            hitSlop={10}
            className="h-[18px] w-[18px] items-center justify-center rounded-full bg-muted-foreground/40 active:opacity-70"
          >
            <X size={11} strokeWidth={3} color={themeColors.card} />
          </Pressable>
        </InputSlot>
      ) : null}
    </Input>
  );
}
