import * as Haptics from "expo-haptics";
import { Search, X } from "lucide-react-native";
import { useState } from "react";
import { Keyboard, Platform, Pressable, ScrollView, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import {
  DayHeading as SectionHeading,
  PageGradient,
  ListNotice,
} from "@/components/list-layout";
import { PageTitle } from "@/components/page-title";
import { Text } from "@/components/ui/text";
import { useSettings, type DataSaverMode } from "@/core/settings";
import { ConnectionSetting } from "@/features/settings/connection-setting";
import { DangerZone } from "@/features/settings/danger-zone";
import { GitSection } from "@/features/settings/git-section";
import { LLMSection } from "@/features/settings/llm-section";
import {
  useAccount,
  useGitSources,
} from "@/features/settings/use-account-settings";
import {
  harnessOptions,
  providerName,
  useAgentCredentials,
  useDefaultHarness,
} from "@/features/settings/use-llm-settings";
import { useLLMProfiles } from "@/features/sessions/use-session";
import { themeColors } from "@/core/theme/tokens";
import { useAuth } from "@/core/auth/auth-context";
import { SearchField } from "@/components/search-field";
import { matchSettings } from "@/features/settings/search";
import { ChoiceSetting, SettingRow } from "@/features/settings/settings-layout";

const powerMode =
  Platform.OS === "android" ? "Battery Saver" : "Low Power Mode";

function playFeedback() {
  void Haptics.selectionAsync().catch(() => undefined);
}

export default function SettingsScreen() {
  const {
    settings,
    hydrated,
    storageWarning,
    isDataSaverActive,
    setDataSaverMode,
    setHapticsEnabled,
  } = useSettings();
  const { session, account } = useAuth();
  const [query, setQuery] = useState<string | null>(null);
  const searching = query !== null;
  const { data: gitSources } = useGitSources();
  const { data: fullAccount } = useAccount();
  const { data: credentials } = useAgentCredentials();
  const { data: profiles } = useLLMProfiles();
  const { data: harness } = useDefaultHarness();
  const { connection, dataSaver, haptics, git, llm, danger } = matchSettings(
    query ?? "",
    account?.email,
    session?.serverUrl,
    {
      git: [
        ...(gitSources?.sources ?? []).flatMap((s) => [
          s.name,
          s.host,
          s.login,
        ]),
        fullAccount?.git_author_name,
        fullAccount?.git_author_email,
      ]
        .filter(Boolean)
        .join(" "),
      llm: [
        ...(credentials ?? []).flatMap((c) => [c.id, providerName(c.provider)]),
        ...(profiles?.profiles ?? []).flatMap((p) => [p.name, p.model]),
        harness && harnessOptions[harness.harness_kind]?.label,
      ]
        .filter(Boolean)
        .join(" "),
    },
  );
  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <PageGradient />
      <View className="min-h-[61px] flex-row items-center gap-1 border-b border-border px-4 py-2">
        {searching ? (
          <SearchField
            autoFocus
            value={query}
            onChangeText={setQuery}
            placeholder="Search settings"
          />
        ) : (
          <PageTitle className="flex-1">Settings</PageTitle>
        )}
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={searching ? "Close search" : "Search settings"}
          onPress={() => {
            Keyboard.dismiss();
            setQuery(searching ? null : "");
          }}
          className="h-11 w-11 items-center justify-center active:opacity-60"
        >
          {searching ? (
            <X size={19} color={themeColors.foreground} />
          ) : (
            <Search size={20} color={themeColors.foreground} />
          )}
        </Pressable>
      </View>
      <ScrollView
        keyboardShouldPersistTaps="handled"
        keyboardDismissMode="on-drag"
        contentContainerClassName="pb-8"
      >
        {!connection && !dataSaver && !haptics && !git && !llm && !danger && (
          <ListNotice
            title="No matching settings"
            action={{ label: "Clear search", onPress: () => setQuery("") }}
          />
        )}
        {connection && (
          <>
            <SectionHeading title="Connection" />
            <ConnectionSetting />
          </>
        )}
        {git && (
          <>
            <SectionHeading title="Git" />
            <GitSection />
          </>
        )}
        {llm && (
          <>
            <SectionHeading title="LLM" />
            <LLMSection />
          </>
        )}
        {(dataSaver || haptics) && (
          <>
            <SectionHeading title="Preferences" />
            {storageWarning && (
              <Text
                accessibilityRole="alert"
                className="px-4 py-2 text-sm text-primary"
              >
                {storageWarning}
              </Text>
            )}
            {hydrated ? (
              <>
                {dataSaver && (
                  <ChoiceSetting<DataSaverMode>
                    title="Data saver"
                    description={
                      isDataSaverActive
                        ? "Reduced refresh rate"
                        : "Standard refresh rate"
                    }
                    value={settings.dataSaverMode}
                    options={{
                      auto: {
                        label: "Auto",
                        detail: `Turn on with ${powerMode}.`,
                      },
                      on: {
                        label: "On",
                        detail:
                          "Refresh less often and use fewer chart points.",
                      },
                      off: {
                        label: "Off",
                        detail:
                          "Keep the standard refresh rate and chart detail.",
                      },
                    }}
                    onChange={(mode) => {
                      setDataSaverMode(mode);
                      if (settings.hapticsEnabled) playFeedback();
                    }}
                  />
                )}
                {dataSaver && haptics && (
                  <View className="mx-4 h-px bg-border" />
                )}
                {haptics && (
                  <SettingRow
                    title="Haptic feedback"
                    description="Taps and chart interactions"
                    value={settings.hapticsEnabled}
                    onChange={(enabled) => {
                      setHapticsEnabled(enabled);
                      if (enabled) playFeedback();
                    }}
                  />
                )}
              </>
            ) : (
              <Text
                accessibilityLiveRegion="polite"
                className="px-4 py-4 text-sm text-muted-foreground"
              >
                Loading preferences…
              </Text>
            )}
          </>
        )}
        {danger && (
          <>
            <SectionHeading title="Danger zone" />
            <DangerZone />
          </>
        )}
      </ScrollView>
    </SafeAreaView>
  );
}
