/** Mobius logo palette. Keep native props in sync with the dark theme in global.css. */
export const themeColors = {
  background: "#131318",
  foreground: "#f3f2f5",
  card: "#1d1d24",
  cardForeground: "#f3f2f5",
  popover: "#1d1d24",
  popoverForeground: "#f3f2f5",
  primary: "#ff825f",
  primaryForeground: "#131318",
  secondary: "#282830",
  secondaryForeground: "#f3f2f5",
  muted: "#282830",
  mutedForeground: "#afafb9",
  accent: "#32323c",
  accentForeground: "#f3f2f5",
  destructive: "#ff737e",
  border: "#3c3c48",
  input: "#747482",
  ring: "#d1f98d",
  sidebar: "#18181e",
  sidebarForeground: "#f3f2f5",
  sidebarAccent: "#392722",
  sidebarAccentForeground: "#ff825f",
  sidebarBorder: "#3c3c48",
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
