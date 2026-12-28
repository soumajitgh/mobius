/** Black and orange palette. Keep native props in sync with the dark theme in global.css. */
export const themeColors = {
  background: "#0b0907",
  foreground: "#fff3e6",
  card: "#17100b",
  cardForeground: "#fff3e6",
  popover: "#17100b",
  popoverForeground: "#fff3e6",
  primary: "#ff6b1a",
  primaryForeground: "#0b0907",
  secondary: "#231710",
  secondaryForeground: "#fff3e6",
  muted: "#231710",
  mutedForeground: "#c9ab93",
  accent: "#2e1d12",
  accentForeground: "#fff3e6",
  destructive: "#ff737e",
  border: "#36251a",
  input: "#553a27",
  ring: "#ff6b1a",
  sidebar: "#120c08",
  sidebarForeground: "#fff3e6",
  sidebarAccent: "#3d1f0c",
  sidebarAccentForeground: "#ff6b1a",
  sidebarBorder: "#36251a",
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
