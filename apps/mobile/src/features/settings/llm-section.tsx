import { useState } from "react";
import { Alert, View } from "react-native";

import { ListNotice } from "@/shared/components/list-layout";
import { Text } from "@/shared/ui/text";
import { isApiError } from "@/core/api";
import { ModelPicker, useLLMProfiles } from "@/features/models";

import { WebSettingsLink } from "./git-section";
import {
  ChoiceSetting,
  SettingRow,
  SettingSheet,
  useSelectionFeedback,
} from "./settings-layout";
import { settingsErrorMessage } from "./use-account-settings";
import {
  harnessOptions,
  isSubscription,
  providerName,
  useAgentCredentials,
  useDefaultHarness,
  useSetDefaultHarness,
  useSetDefaultProfile,
  type LLMProfile,
  type ProviderConnection,
  type SessionHarness,
} from "./use-llm-settings";

function Divider() {
  return <View className="mx-4 h-px bg-border" />;
}

function Loading({ label }: { label: string }) {
  return (
    <Text
      accessibilityLiveRegion="polite"
      className="px-4 py-4 text-sm text-muted-foreground"
    >
      {label}
    </Text>
  );
}

const webLLMPath = "/web/settings/llm";

function ProvidersSetting({
  credentials,
}: {
  credentials: ProviderConnection[];
}) {
  const [open, setOpen] = useState(false);
  const groups = [
    {
      title: "Subscriptions",
      data: credentials.filter(
        (c) =>
          c.auth_method === "subscription" || isSubscription(c.provider_id),
      ),
    },
    {
      title: "API keys",
      data: credentials.filter(
        (c) =>
          c.auth_method !== "subscription" && !isSubscription(c.provider_id),
      ),
    },
  ].filter((group) => group.data.length > 0);
  const names = [
    ...new Set(credentials.map((c) => providerName(c.provider_id))),
  ];
  return (
    <>
      <SettingRow
        title="Providers"
        description={
          names.length
            ? names.join(", ")
            : "Add a subscription or API key on the web"
        }
        value={`${credentials.length} connected`}
        onPress={() => setOpen(true)}
      />
      {open && (
        <SettingSheet title="LLM providers" close={() => setOpen(false)}>
          {credentials.length === 0 && (
            <Text className="py-3 text-[15px] leading-5 text-foreground">
              No providers are connected yet.
            </Text>
          )}
          {groups.map((group) => (
            <View key={group.title} className="pt-3">
              <Text
                accessibilityRole="header"
                className="font-sans-medium text-[13px] text-muted-foreground"
              >
                {group.title}
              </Text>
              {group.data.map((credential) => (
                <View
                  key={credential.id}
                  accessible
                  className="min-h-16 justify-center gap-0.5 border-b border-border py-3"
                >
                  <Text className="font-sans-medium text-[15px] text-foreground">
                    {providerName(credential.provider_id)}
                  </Text>
                  <Text
                    selectable
                    className="font-mono text-[13px] leading-5 text-muted-foreground"
                  >
                    {credential.name || credential.id}
                  </Text>
                </View>
              ))}
            </View>
          ))}
          <Text className="pt-3 text-[13px] leading-5 text-muted-foreground">
            Connect subscriptions, change API keys and manage presets in the web
            dashboard.
          </Text>
          <WebSettingsLink
            path={webLLMPath}
            label="Open LLM settings on the web"
          />
        </SettingSheet>
      )}
    </>
  );
}

function DefaultProfileSetting({ profiles }: { profiles: LLMProfile[] }) {
  const [open, setOpen] = useState(false);
  const setDefault = useSetDefaultProfile();
  const feedback = useSelectionFeedback();
  const current = profiles.find((p) => p.is_default);
  return (
    <>
      <SettingRow
        title="Default model"
        description="For compatible new sessions"
        value={current?.model ?? "Choose model"}
        busy={setDefault.isPending}
        onPress={() => setOpen(true)}
      />
      {open && (
        <ModelPicker
          title="Default model"
          profiles={profiles}
          value={current?.id}
          close={() => setOpen(false)}
          onChange={(id) =>
            setDefault.mutate(id, {
              onSuccess: feedback,
              onError: (error) =>
                Alert.alert(
                  "Couldn’t change the default model",
                  isApiError(error) && error.status === 404
                    ? "That model is unavailable. Refresh and try again."
                    : settingsErrorMessage(error, "Please try again."),
                ),
            })
          }
        />
      )}
    </>
  );
}

function DefaultHarnessSetting({ kind }: { kind: SessionHarness }) {
  const setDefault = useSetDefaultHarness();
  const feedback = useSelectionFeedback();
  return (
    <ChoiceSetting<SessionHarness>
      title="Default harness"
      description="Agent for new sessions"
      value={kind}
      options={harnessOptions}
      busy={setDefault.isPending}
      footer={
        <Text className="pt-3 text-[13px] leading-5 text-muted-foreground">
          Existing sessions keep their current agent.
        </Text>
      }
      onChange={(next) =>
        setDefault.mutate(next, {
          onSuccess: feedback,
          onError: (error) =>
            Alert.alert(
              "Couldn’t change the default harness",
              settingsErrorMessage(error, "Please try again."),
            ),
        })
      }
    />
  );
}

/** LLM providers, the default profile and the default harness. */
export function LLMSection() {
  const credentials = useAgentCredentials();
  const profiles = useLLMProfiles();
  const harness = useDefaultHarness();
  const harnessMissing =
    isApiError(harness.error) && harness.error.status === 404;
  const failed = [credentials, profiles].find((q) => q.isError);
  const failedHarness = harness.isError && !harnessMissing;
  const retry = () => {
    if (credentials.isError) void credentials.refetch();
    if (profiles.isError) void profiles.refetch();
    if (failedHarness) void harness.refetch();
  };
  const usable = profiles.data?.items;

  return (
    <>
      {(failed || failedHarness) && (
        <ListNotice
          inline
          title="Couldn’t load some LLM settings"
          message={settingsErrorMessage(
            failed?.error ?? harness.error,
            "Please try again.",
          )}
          action={{ label: "Retry", onPress: retry }}
        />
      )}
      {credentials.data ? (
        <ProvidersSetting credentials={credentials.data} />
      ) : (
        credentials.isPending && <Loading label="Loading LLM providers…" />
      )}
      {usable && usable.length > 0 && (
        <>
          <Divider />
          <DefaultProfileSetting profiles={usable} />
        </>
      )}
      {usable && usable.length === 0 && (
        <ListNotice
          inline
          title="No models available"
          message="Connect a compatible subscription or API key in the web dashboard."
        />
      )}
      {!usable && profiles.isPending && <Loading label="Loading models…" />}
      {harness.data && (
        <>
          <Divider />
          <DefaultHarnessSetting kind={harness.data.harness} />
        </>
      )}
    </>
  );
}
