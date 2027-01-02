import * as Linking from "expo-linking";
import { useState } from "react";
import { Alert, Pressable, View } from "react-native";

import { ListNotice } from "@/shared/components/list-layout";
import { Field } from "@/shared/components/text-field";
import { Text } from "@/shared/ui/text";
import { useAuth } from "@/core/auth/auth-context";

import {
  ChoiceSetting,
  SettingRow,
  SettingSheet,
  useSelectionFeedback,
} from "./settings-layout";
import {
  fieldError,
  settingsErrorMessage,
  useAccount,
  useGitSources,
  useSetDefaultGitProvider,
  useUpdateAccount,
  type GitSource,
} from "./use-account-settings";

function Divider() {
  return <View className="mx-4 h-px bg-border" />;
}

/** Opens a page of the server's web dashboard, where tokens are managed. */
export function WebSettingsLink({
  path,
  label,
}: {
  path: string;
  label: string;
}) {
  const { session } = useAuth();
  if (!session) return null;
  return (
    <Pressable
      accessibilityRole="link"
      onPress={() =>
        void Linking.openURL(session.serverUrl + path).catch(() =>
          Alert.alert("Couldn’t open the web dashboard"),
        )
      }
      className="min-h-12 justify-center active:opacity-60"
    >
      <Text className="font-sans-medium text-sm text-primary">{label}</Text>
    </Pressable>
  );
}

function sourceStatus(source: GitSource) {
  if (!source.connected) return "Not connected";
  return source.login ? `Connected as ${source.login}` : "Connected";
}

function ProvidersSetting({ sources }: { sources: GitSource[] }) {
  const [open, setOpen] = useState(false);
  const connected = sources.filter((s) => s.connected);
  return (
    <>
      <SettingRow
        title="Providers"
        description={
          connected.length
            ? connected.map((s) => s.name).join(", ")
            : "Connect a Git provider on the web"
        }
        value={`${connected.length} connected`}
        onPress={() => setOpen(true)}
      />
      {open && (
        <SettingSheet title="Git providers" close={() => setOpen(false)}>
          {sources.map((source) => (
            <View
              key={source.id}
              accessible
              className="min-h-16 justify-center gap-0.5 border-b border-border py-3"
            >
              <View className="flex-row items-center gap-2">
                <Text className="flex-1 font-sans-medium text-[15px] text-foreground">
                  {source.name}
                </Text>
                {source.default && (
                  <Text className="font-sans-medium text-[13px] text-primary">
                    Default
                  </Text>
                )}
              </View>
              <Text
                className={`text-[13px] leading-5 ${source.connected ? "text-foreground" : "text-muted-foreground"}`}
              >
                {sourceStatus(source)}
              </Text>
              {source.host && (
                <Text
                  selectable
                  className="font-mono text-[13px] leading-5 text-muted-foreground"
                >
                  {source.host}
                </Text>
              )}
            </View>
          ))}
          <Text className="pt-3 text-[13px] leading-5 text-muted-foreground">
            Manage access tokens in the web dashboard.
          </Text>
          <WebSettingsLink
            path="/web/settings/git"
            label="Open Git settings on the web"
          />
        </SettingSheet>
      )}
    </>
  );
}

function DefaultProviderSetting({ sources }: { sources: GitSource[] }) {
  const setDefault = useSetDefaultGitProvider();
  const feedback = useSelectionFeedback();
  const connected = sources.filter(
    (s): s is GitSource & { connectionId: string } =>
      s.connected && Boolean(s.connectionId),
  );
  if (!connected.length) return null;
  const current = connected.find((s) => s.default)?.connectionId ?? "";
  const options = Object.fromEntries(
    connected.map((s) => [
      s.connectionId,
      { label: s.name, detail: sourceStatus(s) },
    ]),
  );
  return (
    <ChoiceSetting<string>
      title="Default provider"
      description="For new projects and sessions without a remote"
      value={current}
      options={options}
      busy={setDefault.isPending}
      onChange={(provider) => {
        setDefault.mutate(provider, {
          onSuccess: feedback,
          onError: (error) =>
            Alert.alert(
              "Couldn’t change the default provider",
              settingsErrorMessage(error, "Please try again."),
            ),
        });
      }}
    />
  );
}

function CommitAuthorSetting() {
  const { data: account } = useAccount();
  const update = useUpdateAccount();
  const feedback = useSelectionFeedback();
  const [form, setForm] = useState<{ name: string; email: string } | null>(
    null,
  );
  if (!account) return null;

  const customName = account.git_author_name ?? "";
  const customEmail = account.git_author_email ?? "";
  const name = customName || account.name;
  const email = customEmail || account.email;
  const close = () => {
    if (update.isPending) return;
    update.reset();
    setForm(null);
  };
  const save = () => {
    if (!form) return;
    update.mutate(
      {
        git_author_name: form.name.trim(),
        git_author_email: form.email.trim(),
      },
      {
        onSuccess: () => {
          feedback();
          update.reset();
          setForm(null);
        },
      },
    );
  };
  const nameError = fieldError(update.error, "git_author_name");
  const emailError = fieldError(update.error, "git_author_email");
  const otherError =
    update.isError && !nameError && !emailError
      ? settingsErrorMessage(update.error, "Couldn’t save. Please try again.")
      : null;

  return (
    <>
      <SettingRow
        title="Commit author"
        description={`${name} <${email}>`}
        value={customName || customEmail ? "Custom" : "Account"}
        onPress={() => setForm({ name: customName, email: customEmail })}
      />
      {form && (
        <SettingSheet title="Commit author" close={close}>
          <Text className="pb-4 text-[13px] leading-5 text-muted-foreground">
            Session commits use this name and email.
          </Text>
          <View className="gap-4">
            <Field
              label="Name"
              value={form.name}
              onChangeText={(next) => setForm({ ...form, name: next })}
              placeholder={account.name}
              maxLength={100}
              autoCapitalize="words"
              autoComplete="off"
              autoCorrect={false}
              returnKeyType="next"
              editable={!update.isPending}
              hint="Leave blank to use your account name."
              error={nameError}
            />
            <Field
              label="Email"
              mono
              value={form.email}
              onChangeText={(next) => setForm({ ...form, email: next })}
              placeholder={account.email}
              maxLength={254}
              keyboardType="email-address"
              autoCapitalize="none"
              autoComplete="off"
              autoCorrect={false}
              spellCheck={false}
              returnKeyType="done"
              onSubmitEditing={save}
              editable={!update.isPending}
              hint="Use a noreply address or leave blank for your account email."
              error={emailError}
            />
          </View>
          {otherError && (
            <Text
              accessibilityRole="alert"
              className="pt-3 text-[13px] leading-5 text-destructive"
            >
              {otherError}
            </Text>
          )}
          <Pressable
            accessibilityRole="button"
            disabled={update.isPending}
            accessibilityState={{
              disabled: update.isPending,
              busy: update.isPending,
            }}
            onPress={save}
            className="mt-5 min-h-12 items-center justify-center rounded-full bg-primary active:opacity-80"
          >
            <Text className="font-sans-semibold text-[15px] text-primary-foreground">
              {update.isPending ? "Saving…" : "Save"}
            </Text>
          </Pressable>
        </SettingSheet>
      )}
    </>
  );
}

/** Git hosting accounts and the identity commits are made with. */
export function GitSection() {
  const sources = useGitSources();
  const list = sources.data?.sources;
  return (
    <>
      {sources.isError && (
        <ListNotice
          inline
          title={
            list ? "Showing saved Git providers" : "Couldn’t load Git providers"
          }
          message={settingsErrorMessage(sources.error, "Please try again.")}
          action={{ label: "Retry", onPress: () => void sources.refetch() }}
        />
      )}
      {list ? (
        <>
          <ProvidersSetting sources={list} />
          {list.some((s) => s.connected) && (
            <>
              <Divider />
              <DefaultProviderSetting sources={list} />
            </>
          )}
        </>
      ) : (
        sources.isPending && (
          <Text
            accessibilityLiveRegion="polite"
            className="px-4 py-4 text-sm text-muted-foreground"
          >
            Loading Git providers…
          </Text>
        )
      )}
      <Divider />
      <CommitAuthorSetting />
    </>
  );
}
