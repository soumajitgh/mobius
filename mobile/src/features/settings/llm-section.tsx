import { useState } from "react";
import { Alert, View } from "react-native";

import { ListNotice } from "@/components/list-layout";
import { Text } from "@/components/ui/text";
import { isApiError } from "@/core/api";
import { useLLMProfiles } from "@/features/sessions/use-session";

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
  providerName,
  useAgentCredentials,
  useDefaultHarness,
  useSetDefaultHarness,
  useSetDefaultProfile,
  type AgentCredential,
  type LLMProfile,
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

function ProvidersSetting({ credentials }: { credentials: AgentCredential[] }) {
  const [open, setOpen] = useState(false);
  const names = [...new Set(credentials.map((c) => providerName(c.provider)))];
  return (
    <>
      <SettingRow
        title="Providers"
        description={
          names.length
            ? names.join(", ")
            : "Add an API key from the web dashboard"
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
          {credentials.map((credential) => (
            <View
              key={credential.id}
              accessible
              className="min-h-16 justify-center gap-0.5 border-b border-border py-3"
            >
              <Text className="font-sans-medium text-[15px] text-foreground">
                {providerName(credential.provider)}
              </Text>
              <Text className="text-[13px] leading-5 text-muted-foreground">
                {credential.auth_type === "oauth" ? "Signed in" : "API key"}
              </Text>
              <Text
                selectable
                className="font-mono text-[13px] leading-5 text-muted-foreground"
              >
                {credential.id}
              </Text>
            </View>
          ))}
          <Text className="pt-3 text-[13px] leading-5 text-muted-foreground">
            Add, replace or remove API keys, sign in to ChatGPT and edit
            profiles in the web dashboard.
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

function profileDetail(profile: LLMProfile) {
  const parts = [profile.model];
  if (profile.thinking) parts.push(`${profile.thinking} thinking`);
  parts.push(
    profile.harnesses
      .map((kind) => harnessOptions[kind]?.label ?? kind)
      .join(", "),
  );
  return parts.join(" · ");
}

function DefaultProfileSetting({ profiles }: { profiles: LLMProfile[] }) {
  const setDefault = useSetDefaultProfile();
  const feedback = useSelectionFeedback();
  const current = profiles.find((p) => p.is_default)?.id ?? "";
  const options = Object.fromEntries(
    profiles.map((p) => [p.id, { label: p.name, detail: profileDetail(p) }]),
  );
  return (
    <ChoiceSetting<string>
      title="Default profile"
      description="Used by new sessions when their harness can run it"
      value={current}
      options={options}
      busy={setDefault.isPending}
      footer={
        <Text className="pt-3 text-[13px] leading-5 text-muted-foreground">
          Only profiles with an active API key appear here.
        </Text>
      }
      onChange={(id) =>
        setDefault.mutate(id, {
          onSuccess: feedback,
          onError: (error) =>
            Alert.alert(
              "Couldn’t change the default profile",
              isApiError(error) && error.status === 404
                ? "That profile no longer exists. Refresh and try again."
                : settingsErrorMessage(error, "Please try again."),
            ),
        })
      }
    />
  );
}

function DefaultHarnessSetting({ kind }: { kind: SessionHarness }) {
  const setDefault = useSetDefaultHarness();
  const feedback = useSelectionFeedback();
  return (
    <ChoiceSetting<SessionHarness>
      title="Default harness"
      description="New sessions run it unless you choose another"
      value={kind}
      options={harnessOptions}
      busy={setDefault.isPending}
      footer={
        <Text className="pt-3 text-[13px] leading-5 text-muted-foreground">
          Existing sessions keep their harness.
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
  const usable = profiles.data?.profiles;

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
          title="No usable profiles"
          message="Create a profile for an API key provider in the web dashboard."
        />
      )}
      {!usable && profiles.isPending && <Loading label="Loading profiles…" />}
      {harness.data && (
        <>
          <Divider />
          <DefaultHarnessSetting kind={harness.data.harness_kind} />
        </>
      )}
    </>
  );
}
