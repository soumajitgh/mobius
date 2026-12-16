/** Graphite palette. Keep native props in sync with the dark theme in global.css. */
export const themeColors = {
  background: "#131318",
  foreground: "#fff8e8",
  card: "#1e1e26",
  cardForeground: "#fff8e8",
  popover: "#1e1e26",
  popoverForeground: "#fff8e8",
  primary: "#ff825f",
  primaryForeground: "#131318",
  secondary: "#2c2c36",
  secondaryForeground: "#fff8e8",
  muted: "#2c2c36",
  mutedForeground: "#b1afbc",
  accent: "#34333e",
  accentForeground: "#fff8e8",
  destructive: "#ff737e",
  border: "#383741",
  input: "#54525f",
  ring: "#ff825f",
  sidebar: "#19191f",
  sidebarForeground: "#fff8e8",
  sidebarAccent: "#392821",
  sidebarAccentForeground: "#ff825f",
  sidebarBorder: "#383741",
  statusReady: "#d1f98d",
  statusBuilding: "#9edfff",
  statusQueued: "#c4b3ff",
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
  wordmark: "Geist_800ExtraBold",
  sansBold: "Geist_700Bold",
  mono: "GeistMono_400Regular",
  monoMedium: "GeistMono_500Medium",
  monoSemibold: "GeistMono_600SemiBold",
  monoBold: "GeistMono_700Bold",
} as const;
