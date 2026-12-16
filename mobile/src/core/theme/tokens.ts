/** Graphite palette. Keep native props in sync with the dark theme in global.css. */
export const themeColors = {
  background: "#101114",
  foreground: "#f4f5f7",
  card: "#1b1c21",
  cardForeground: "#f4f5f7",
  popover: "#1b1c21",
  popoverForeground: "#f4f5f7",
  primary: "#ff967d",
  primaryForeground: "#1b1c21",
  secondary: "#282a31",
  secondaryForeground: "#f4f5f7",
  muted: "#282a31",
  mutedForeground: "#a5a7b1",
  accent: "#282a31",
  accentForeground: "#f4f5f7",
  destructive: "#ff6467",
  border: "#292b31",
  input: "#353740",
  ring: "#797d8d",
  sidebar: "#121317",
  sidebarForeground: "#f4f5f7",
  sidebarAccent: "#282a31",
  sidebarAccentForeground: "#f4f5f7",
  sidebarBorder: "#282a31",
  statusReady: "#3ac472",
  statusBuilding: "#57a5f0",
  statusQueued: "#e4b340",
} as const;

/**
 * Chart series colors aligned with server/internal/transport/web/styles/input.css
 * (--series-0 through --series-8).
 */
export const seriesColors = [
  "#737373",
  "#338ced",
  "#e76624",
  "#00a888",
  "#d28e05",
  "#e24d8b",
  "#0aac23",
  "#9887ef",
  "#eb6263",
] as const;

export function seriesColorForSlot(slot: number): string {
  if (slot >= 0 && slot < seriesColors.length) {
    return seriesColors[slot];
  }
  return seriesColors[0];
}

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
