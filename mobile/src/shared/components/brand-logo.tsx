import { Text, type TextProps } from "react-native";

import { fontFamilies, themeColors } from "@/core/theme/tokens";

type BrandLogoProps = Omit<TextProps, "children"> & {
  size?: number;
};

/**
 * Matches `.admin-brand` in server/internal/transport/web/styles/input.css:
 * Geist Bold, lowercase "mobius", 22px (1.375rem), leading-none, -0.065em tracking.
 */
export function BrandLogo({ size = 22, style, ...props }: BrandLogoProps) {
  return (
    <Text
      accessibilityRole="header"
      accessibilityLabel="mobius"
      {...props}
      style={[
        {
          fontFamily: fontFamilies.sansBold,
          fontSize: size,
          lineHeight: size,
          letterSpacing: size * -0.065,
          color: themeColors.sidebarForeground,
        },
        style,
      ]}
    >
      mobius
    </Text>
  );
}
