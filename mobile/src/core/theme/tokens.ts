/**
 * Dark shadcn default neutral palette aligned with server/internal/web
 * (Basecoat Vega + styles/input.css). Use Tailwind/NativeWind classes where
 * possible; use these values for native props that require literal color strings.
 */
export const themeColors = {
  background: "#0a0a0a",
  foreground: "#fafafa",
  card: "#171717",
  cardForeground: "#fafafa",
  popover: "#171717",
  popoverForeground: "#fafafa",
  primary: "#e5e5e5",
  primaryForeground: "#171717",
  secondary: "#262626",
  secondaryForeground: "#fafafa",
  muted: "#262626",
  mutedForeground: "#a1a1a1",
  accent: "#262626",
  accentForeground: "#fafafa",
  destructive: "#ff6467",
  border: "#262626",
  input: "#2e2e2e",
  ring: "#737373",
  sidebar: "#171717",
  sidebarForeground: "#fafafa",
  sidebarAccent: "#262626",
  sidebarAccentForeground: "#fafafa",
  sidebarBorder: "#262626",
  statusReady: "#3ac472",
  statusBuilding: "#57a5f0",
  statusQueued: "#e4b340",
} as const;

export const fontFamilies = {
  sans: "Geist_400Regular",
  sansMedium: "Geist_500Medium",
  sansSemibold: "Geist_600SemiBold",
  sansBold: "Geist_700Bold",
  mono: "GeistMono_400Regular",
  monoMedium: "GeistMono_500Medium",
  monoSemibold: "GeistMono_600SemiBold",
  monoBold: "GeistMono_700Bold",
} as const;
