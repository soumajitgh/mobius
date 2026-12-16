import { Text, type TextProps } from "react-native";

import { fontFamilies, themeColors } from "@/core/theme/tokens";

type PageTitleProps = Omit<TextProps, "children"> & {
  children: string;
  size?: number;
};

/**
 * Large lowercase page heading using the brand typeface.
 * Geist Bold, tight -0.035em tracking, lowercase.
 */
export function PageTitle({
  children,
  size = 23,
  style,
  ...props
}: PageTitleProps) {
  return (
    <Text
      accessibilityRole="header"
      {...props}
      style={[
        {
          fontFamily: fontFamilies.sansSemibold,
          fontSize: size,
          lineHeight: Math.round(size * 1.16),
          letterSpacing: size * -0.035,
          color: themeColors.foreground,
        },
        style,
      ]}
    >
      {children}
    </Text>
  );
}
