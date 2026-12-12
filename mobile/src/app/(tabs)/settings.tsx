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

import { GroupHeader } from "@/components/grouped-list";
import { SegmentedControl } from "@/components/segmented-control";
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
        contentContainerClassName="pb-8"
        showsVerticalScrollIndicator={false}
      >
        <HStack className="min-h-[61px] items-center border-b border-border px-4">
          <PageTitle>Settings</PageTitle>
        </HStack>

        <GroupHeader title="Connection" />
        <VStack className="mx-4 gap-3 border-b border-border pt-1 pb-4">
          <HStack className="items-center gap-3">
            <Server
              color={themeColors.mutedForeground}
              size={17}
              strokeWidth={1.75}
            />
            <VStack className="min-w-0 flex-1 gap-0.5">
              <Text className="text-xs text-muted-foreground">Server</Text>
              <Text
                className="font-mono text-[13px] text-foreground"
                numberOfLines={1}
              >
                {session?.serverUrl ?? "Not connected"}
              </Text>
            </VStack>
            {session ? (
              <Box className="h-2 w-2 rounded-full bg-status-ready" />
            ) : null}
          </HStack>

          {account ? (
            <HStack className="items-center gap-3 border-t border-border pt-3">
              <User
                color={themeColors.mutedForeground}
                size={17}
                strokeWidth={1.75}
              />
              <VStack className="min-w-0 flex-1 gap-0.5">
                <Text className="text-xs text-muted-foreground">Account</Text>
                <Text
                  className="font-sans-medium text-sm text-foreground"
                  numberOfLines={1}
                >
                  {account.email}
                </Text>
              </VStack>
            </HStack>
          ) : null}
        </VStack>

        <GroupHeader title="Preferences" />
        <VStack className="mx-4 gap-3 border-b border-border pt-1 pb-4">
          <VStack className="gap-2">
            <HStack className="items-center gap-2.5">
              <BatteryCharging
                color={
                  isDataSaverActive
                    ? themeColors.statusQueued
                    : themeColors.mutedForeground
                }
                size={17}
                strokeWidth={1.75}
              />
              <VStack className="min-w-0 flex-1 gap-0.5">
                <Text className="font-sans-medium text-sm text-foreground">
                  Data saver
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

            <SegmentedControl
              options={DATA_SAVER_OPTIONS}
              value={settings.dataSaverMode}
              onChange={setDataSaverMode}
              hapticsEnabled={settings.hapticsEnabled}
            />
          </VStack>

          <HStack className="items-center justify-between gap-3 border-t border-border pt-3">
            <HStack className="min-w-0 flex-1 items-center gap-2.5">
              <Smartphone
                color={themeColors.mutedForeground}
                size={17}
                strokeWidth={1.75}
              />
              <VStack className="min-w-0 flex-1 gap-0.5">
                <Text className="font-sans-medium text-sm text-foreground">
                  Haptic feedback
                </Text>
                <Text className="text-xs text-muted-foreground">
                  Vibrate on taps and chart scrubs
                </Text>
              </VStack>
            </HStack>
            <Switch
              accessibilityLabel="Haptic feedback"
              value={settings.hapticsEnabled}
              onValueChange={handleToggleHaptics}
              trackColor={{
                false: themeColors.secondary,
                true: themeColors.primary,
              }}
              thumbColor={themeColors.foreground}
            />
          </HStack>
        </VStack>

        <Pressable
          accessibilityRole="button"
          onPress={handleUnpair}
          disabled={unpairing}
          className={`mx-4 mt-2 min-h-12 flex-row items-center gap-3 py-2 ${
            unpairing ? "opacity-60" : "active:opacity-80"
          }`}
        >
          <LogOut color={themeColors.destructive} size={17} strokeWidth={2} />
          <Text className="font-sans-medium text-sm text-destructive">
            {unpairing ? "Unpairing..." : "Unpair device"}
          </Text>
        </Pressable>
      </ScrollView>
    </SafeAreaView>
  );
}
