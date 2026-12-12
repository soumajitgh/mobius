import { Text, type TextProps } from "react-native";

import { fontFamilies, themeColors } from "@/core/theme/tokens";

type PageTitleProps = Omit<TextProps, "children"> & {
  children: string;
  size?: number;
};

/**
 * Large lowercase page heading using the brand typeface.
 * Geist Bold, tight -0.05em tracking, lowercase.
 */
export function PageTitle({
  children,
  size = 28,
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
          lineHeight: Math.round(size * 1.16),
          letterSpacing: size * -0.05,
          color: themeColors.foreground,
        },
        style,
      ]}
    >
      {children.toLowerCase()}
    </Text>
  );
}
