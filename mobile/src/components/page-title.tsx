import { Text, type TextProps } from "react-native";

import { fontFamilies, themeColors } from "@/core/theme/tokens";

type PageTitleProps = Omit<TextProps, "children"> & {
  children: string;
  size?: number;
};

/**
 * Large lowercase page heading matching the BrandLogo typography:
 * Geist Bold, tight -0.065em tracking, lowercase.
 */
export function PageTitle({
  children,
  size = 30,
  style,
  ...props
}: PageTitleProps) {
  return (
    <Text
      accessibilityRole="header"
      {...props}
      style={[
        {
          fontFamily: fontFamilies.sansBold,
          fontSize: size,
          lineHeight: Math.round(size * 1.08),
          letterSpacing: size * -0.065,
          color: themeColors.foreground,
        },
        style,
      ]}
    >
      {children.toLowerCase()}
    </Text>
  );
}
