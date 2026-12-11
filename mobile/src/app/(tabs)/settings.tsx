import * as Haptics from "expo-haptics";
import {
  BatteryCharging,
  LogOut,
  Server,
  Smartphone,
  User,
} from "lucide-react-native";
import { useState } from "react";
import { Alert, Pressable, ScrollView, Switch } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { PageTitle } from "@/components/page-title";
import { Box } from "@/components/ui/box";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { useAuth } from "@/core/auth/auth-context";
import { useSettings, type DataSaverMode } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

const DATA_SAVER_OPTIONS: { id: DataSaverMode; label: string }[] = [
  { id: "auto", label: "Auto" },
  { id: "on", label: "On" },
  { id: "off", label: "Off" },
];

export default function SettingsScreen() {
  const { session, account, unpair } = useAuth();
  const {
    settings,
    osLowPower,
    isDataSaverActive,
    setDataSaverMode,
    setHapticsEnabled,
  } = useSettings();
  const [unpairing, setUnpairing] = useState(false);

  const handleSelectDataSaver = (mode: DataSaverMode) => {
    if (mode === settings.dataSaverMode) return;
    if (settings.hapticsEnabled) {
      void Haptics.selectionAsync().catch(() => undefined);
    }
    setDataSaverMode(mode);
  };

  const handleToggleHaptics = (next: boolean) => {
    setHapticsEnabled(next);
    if (next) {
      void Haptics.selectionAsync().catch(() => undefined);
    }
  };

  const handleUnpair = () => {
    Alert.alert(
      "Unpair device?",
      "You will need to scan the QR code or sign in again to reconnect to this server.",
      [
        { text: "Cancel", style: "cancel" },
        {
          text: "Unpair",
          style: "destructive",
          onPress: () => {
            setUnpairing(true);
            void unpair().finally(() => setUnpairing(false));
          },
        },
      ],
    );
  };

  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <ScrollView
        className="flex-1"
        contentContainerClassName="gap-5 px-4 pt-3 pb-8"
        showsVerticalScrollIndicator={false}
      >
        <PageTitle>settings</PageTitle>

        {/* Global Resource & Data Saver */}
        <VStack space="xs">
          <Text className="font-sans-medium text-[11px] tracking-wider text-muted-foreground uppercase">
            Performance &amp; Data
          </Text>
          <VStack className="divide-y divide-border/70 border-y border-border/70">
            <VStack className="gap-2.5 py-3">
              <HStack className="items-center justify-between gap-3">
                <HStack className="min-w-0 flex-1 items-center gap-2.5">
                  <BatteryCharging
                    color={
                      isDataSaverActive
                        ? themeColors.statusQueued
                        : themeColors.mutedForeground
                    }
                    size={17}
                    strokeWidth={1.75}
                  />
                  <VStack className="min-w-0 flex-1">
                    <Text className="font-sans-medium text-sm text-foreground">
                      Data Saver
                    </Text>
                    <Text className="text-xs text-muted-foreground">
                      {settings.dataSaverMode === "auto"
                        ? osLowPower
                          ? "Active (following Low Power Mode)"
                          : "Follows device Low Power Mode"
                        : settings.dataSaverMode === "on"
                          ? "Reduced polling and chart density"
                          : "Standard live refresh intervals"}
                    </Text>
                  </VStack>
                </HStack>
              </HStack>

              <HStack className="rounded-xl border border-border bg-card p-1">
                {DATA_SAVER_OPTIONS.map((opt) => {
                  const active = settings.dataSaverMode === opt.id;
                  return (
                    <Pressable
                      key={opt.id}
                      onPress={() => handleSelectDataSaver(opt.id)}
                      accessibilityRole="tab"
                      accessibilityState={{ selected: active }}
                      className={`flex-1 items-center rounded-lg py-1.5 ${
                        active
                          ? "bg-primary"
                          : "bg-transparent active:opacity-70"
                      }`}
                    >
                      <Text
                        className={`text-xs ${
                          active
                            ? "font-sans-semibold text-primary-foreground"
                            : "font-sans-medium text-muted-foreground"
                        }`}
                      >
                        {opt.label}
                      </Text>
                    </Pressable>
                  );
                })}
              </HStack>
            </VStack>

            <HStack className="items-center justify-between gap-3 py-3">
              <HStack className="min-w-0 flex-1 items-center gap-2.5">
                <Smartphone
                  color={themeColors.mutedForeground}
                  size={17}
                  strokeWidth={1.75}
                />
                <VStack className="min-w-0 flex-1">
                  <Text className="font-sans-medium text-sm text-foreground">
                    Haptic Feedback
                  </Text>
                  <Text className="text-xs text-muted-foreground">
                    Subtle vibration on controls and chart scrub
                  </Text>
                </VStack>
              </HStack>
              <Switch
                value={settings.hapticsEnabled}
                onValueChange={handleToggleHaptics}
                trackColor={{
                  false: themeColors.secondary,
                  true: themeColors.statusReady,
                }}
                thumbColor={themeColors.foreground}
              />
            </HStack>
          </VStack>
        </VStack>

        {/* Server Connection */}
        <VStack space="xs">
          <Text className="font-sans-medium text-[11px] tracking-wider text-muted-foreground uppercase">
            Server Connection
          </Text>
          <VStack className="divide-y divide-border/70 border-y border-border/70">
            <HStack className="items-center gap-3 py-3">
              <Server
                color={themeColors.mutedForeground}
                size={17}
                strokeWidth={1.75}
              />
              <VStack className="min-w-0 flex-1">
                <Text className="text-xs text-muted-foreground">Server</Text>
                <Text
                  className="font-mono text-xs text-foreground"
                  numberOfLines={1}
                >
                  {session?.serverUrl ?? "Not connected"}
                </Text>
              </VStack>
              <Box className="h-2 w-2 rounded-full bg-[#3ac472]" />
            </HStack>

            {account ? (
              <HStack className="items-center gap-3 py-3">
                <User
                  color={themeColors.mutedForeground}
                  size={17}
                  strokeWidth={1.75}
                />
                <VStack className="min-w-0 flex-1">
                  <Text className="text-xs text-muted-foreground">Account</Text>
                  <Text
                    className="font-sans-medium text-xs text-foreground"
                    numberOfLines={1}
                  >
                    {account.email}
                  </Text>
                </VStack>
              </HStack>
            ) : null}
          </VStack>
        </VStack>

        <Pressable
          onPress={handleUnpair}
          disabled={unpairing}
          className={`flex-row items-center justify-center gap-2 rounded-full border border-destructive/30 bg-destructive/10 py-2.5 ${
            unpairing ? "opacity-60" : "active:opacity-80"
          }`}
        >
          <LogOut color={themeColors.destructive} size={15} strokeWidth={2} />
          <Text className="font-sans-medium text-sm text-destructive">
            {unpairing ? "Unpairing..." : "Unpair Device"}
          </Text>
        </Pressable>
      </ScrollView>
    </SafeAreaView>
  );
}
