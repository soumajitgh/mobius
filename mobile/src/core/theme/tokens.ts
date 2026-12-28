/** Midnight palette. Keep native props in sync with the dark theme in global.css. */
export const themeColors = {
  background: "#080b12",
  foreground: "#e2e8f0",
  card: "#131823",
  cardForeground: "#e2e8f0",
  popover: "#131823",
  popoverForeground: "#e2e8f0",
  primary: "#f0f6ff",
  primaryForeground: "#080b12",
  secondary: "#1c2432",
  secondaryForeground: "#e2e8f0",
  muted: "#1c2432",
  mutedForeground: "#94a3b8",
  accent: "#263246",
  accentForeground: "#e2e8f0",
  destructive: "#ff737e",
  border: "#303d52",
  input: "#63748d",
  ring: "#f0f6ff",
  sidebar: "#0e131e",
  sidebarForeground: "#e2e8f0",
  sidebarAccent: "#24334a",
  sidebarAccentForeground: "#f0f6ff",
  sidebarBorder: "#303d52",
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
