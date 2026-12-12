import type { LucideIcon } from "lucide-react-native";
import React from "react";

import { Button, ButtonIcon } from "@/components/ui/button";
import { themeColors } from "@/core/theme/tokens";

type IconButtonProps = {
  icon: LucideIcon;
  /** Spoken name of the action, such as "Star project". */
  label: string;
  onPress: () => void;
  /** outline is a raised, bordered button; ghost has no surface until pressed. */
  variant?: "outline" | "ghost";
  /** Tints and fills the icon to show an on state, such as a set star. */
  activeColor?: string;
  active?: boolean;
  role?: "button" | "link";
  disabled?: boolean;
};

/**
 * Icon-only button built on the gluestack Button: 36pt square with a
 * 16pt glyph and a 44pt touch target.
 */
export function IconButton({
  icon,
  label,
  onPress,
  variant = "outline",
  activeColor,
  active = false,
  role = "button",
  disabled = false,
}: IconButtonProps) {
  const tint = active && activeColor ? activeColor : themeColors.foreground;
  return (
    <Button
      variant={variant}
      size="icon"
      onPress={onPress}
      isDisabled={disabled}
      accessibilityRole={role}
      accessibilityLabel={label}
      accessibilityState={active ? { selected: true } : undefined}
      hitSlop={4}
      className={`h-9 w-9 rounded-xl p-0 shadow-none ${variant === "outline" ? "bg-card dark:bg-card" : ""}`}
    >
      <ButtonIcon
        as={icon}
        height={16}
        width={16}
        color={tint}
        fill={active && activeColor ? activeColor : "transparent"}
      />
    </Button>
  );
}
