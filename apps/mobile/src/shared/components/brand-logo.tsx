import { Text, type TextProps } from "react-native";

import { fontFamilies, themeColors } from "@/core/theme/tokens";

type BrandLogoProps = Omit<TextProps, "children"> & {
  size?: number;
};

/**
 * Matches the wordmark in apps/web/src/features/navigation/components/admin-sidebar.tsx:
 * Geist ExtraBold, lowercase "mobius", 22px (1.375rem), leading-none, -0.048em tracking.
 */
export function BrandLogo({ size = 22, style, ...props }: BrandLogoProps) {
  return (
    <Text
      accessibilityRole="header"
      accessibilityLabel="mobius"
      {...props}
      style={[
        {
          fontFamily: fontFamilies.wordmark,
          fontSize: size,
          lineHeight: size,
          letterSpacing: size * -0.048,
          color: themeColors.sidebarForeground,
        },
        style,
      ]}
    >
      mobius
    </Text>
  );
}
