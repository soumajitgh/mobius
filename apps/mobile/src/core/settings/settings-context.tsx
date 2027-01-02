import * as Battery from "expo-battery";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";

import { loadAllSettings, saveSetting } from "./storage";

export type DataSaverMode = "auto" | "on" | "off";

export type AppSettings = {
  /**
   * Global resource & data saver mode:
   * - "auto": follows OS Low Power Mode / Battery Saver
   * - "on": always reduce polling frequency and chart point resolution
   * - "off": always use standard refresh intervals
   */
  dataSaverMode: DataSaverMode;
  hapticsEnabled: boolean;
};

const DEFAULT_SETTINGS: AppSettings = {
  dataSaverMode: "auto",
  hapticsEnabled: true,
};

type SettingsContextValue = {
  settings: AppSettings;
  hydrated: boolean;
  storageWarning: string | null;
  /** Whether the OS currently reports Low Power Mode / Battery Saver. */
  osLowPower: boolean;
  /** Effective global Data Saver state derived from settings + OS battery state. */
  isDataSaverActive: boolean;
  setDataSaverMode: (mode: DataSaverMode) => void;
  setHapticsEnabled: (enabled: boolean) => void;
};

const SettingsContext = createContext<SettingsContextValue | null>(null);

function parseDataSaverMode(raw?: string): DataSaverMode {
  if (raw === "on" || raw === "off" || raw === "auto") return raw;
  return DEFAULT_SETTINGS.dataSaverMode;
}

export function SettingsProvider({ children }: { children: ReactNode }) {
  const [settings, setSettings] = useState<AppSettings>(DEFAULT_SETTINGS);
  const [hydrated, setHydrated] = useState(false);
  const [storageWarning, setStorageWarning] = useState<string | null>(null);
  const [osLowPower, setOsLowPower] = useState(false);

  // Hydrate persisted preferences from local key-value storage.
  useEffect(() => {
    let mounted = true;
    void loadAllSettings()
      .then((raw) => {
        if (!mounted) return;
        setSettings({
          dataSaverMode: parseDataSaverMode(raw.data_saver_mode),
          hapticsEnabled:
            raw.haptics_enabled !== undefined
              ? raw.haptics_enabled === "true"
              : DEFAULT_SETTINGS.hapticsEnabled,
        });
      })
      .catch(() => {
        if (mounted)
          setStorageWarning("Couldn’t load preferences. Using defaults.");
      })
      .finally(() => {
        if (mounted) setHydrated(true);
      });
    return () => {
      mounted = false;
    };
  }, []);

  // Track OS Low Power Mode globally so any screen/hook can react to it.
  useEffect(() => {
    let mounted = true;
    void Battery.isLowPowerModeEnabledAsync()
      .then((enabled) => {
        if (mounted) setOsLowPower(enabled);
      })
      .catch(() => {
        // Ignore on unsupported environments (simulators/web).
      });
    const sub = Battery.addLowPowerModeListener(({ lowPowerMode }) => {
      setOsLowPower(lowPowerMode);
    });
    return () => {
      mounted = false;
      sub.remove();
    };
  }, []);

  const setDataSaverMode = useCallback((mode: DataSaverMode) => {
    setSettings((prev) => ({ ...prev, dataSaverMode: mode }));
    void saveSetting("data_saver_mode", mode).catch(() =>
      setStorageWarning("Some changes may be lost when you restart the app."),
    );
  }, []);

  const setHapticsEnabled = useCallback((enabled: boolean) => {
    setSettings((prev) => ({ ...prev, hapticsEnabled: enabled }));
    void saveSetting("haptics_enabled", String(enabled)).catch(() =>
      setStorageWarning("Some changes may be lost when you restart the app."),
    );
  }, []);

  const isDataSaverActive =
    settings.dataSaverMode === "on" ||
    (settings.dataSaverMode === "auto" && osLowPower);

  const value = useMemo<SettingsContextValue>(
    () => ({
      settings,
      hydrated,
      storageWarning,
      osLowPower,
      isDataSaverActive,
      setDataSaverMode,
      setHapticsEnabled,
    }),
    [
      settings,
      hydrated,
      storageWarning,
      osLowPower,
      isDataSaverActive,
      setDataSaverMode,
      setHapticsEnabled,
    ],
  );

  return (
    <SettingsContext.Provider value={value}>
      {children}
    </SettingsContext.Provider>
  );
}

export function useSettings(): SettingsContextValue {
  const ctx = useContext(SettingsContext);
  if (!ctx) {
    throw new Error("useSettings must be used inside SettingsProvider");
  }
  return ctx;
}
