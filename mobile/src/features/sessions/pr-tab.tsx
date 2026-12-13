import * as Linking from "expo-linking";
import {
  ArrowUpRight,
  GitPullRequest,
  RefreshCw,
  Sparkles,
  Upload,
  type LucideIcon,
} from "lucide-react-native";
import React, { useState } from "react";
import {
  ActivityIndicator,
  Pressable,
  RefreshControl,
  ScrollView,
  Switch,
  TextInput,
  View,
  type TextInputProps,
} from "react-native";

import { IconButton } from "@/components/icon-button";
import { ListNotice } from "@/components/list-layout";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { EmptyState } from "@/features/projects/list-parts";
import { pullRequestStyle, StatusDot } from "@/features/projects/status";

import { SectionHeading } from "./review-parts";
import type { SessionPRDraft, SessionPullRequestView } from "./transcript";

/** Labelled input on the raised card surface, outlined in coral while focused. */
function Field({
  label,
  mono = false,
  minHeight,
  ...input
}: { label: string; mono?: boolean; minHeight?: number } & TextInputProps) {
  const [focused, setFocused] = useState(false);
  return (
    <View className="gap-1.5">
      <Text className="font-sans-medium text-[13px] text-muted-foreground">
        {label}
      </Text>
      <TextInput
        {...input}
        accessibilityLabel={label}
        placeholderTextColor={themeColors.mutedForeground}
        onFocus={() => setFocused(true)}
        onBlur={() => setFocused(false)}
        style={{
          minHeight: minHeight ?? 48,
          borderColor: focused ? themeColors.primary : themeColors.border,
        }}
        className={`rounded-xl border bg-card px-3.5 py-3 text-[15px] leading-5 text-foreground ${
          mono ? "font-mono" : "font-sans"
        }`}
      />
    </View>
  );
}

function ActionButton({
  label,
  icon: Icon,
  primary = false,
  loading,
  disabled,
  onPress,
}: {
  label: string;
  icon: LucideIcon;
  primary?: boolean;
  loading: boolean;
  disabled: boolean;
  onPress: () => void;
}) {
  const tint = primary ? themeColors.primaryForeground : themeColors.foreground;
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityState={{ disabled: disabled || loading, busy: loading }}
      disabled={disabled || loading}
      onPress={onPress}
      className={`min-h-12 flex-row items-center justify-center gap-2 rounded-xl px-4 py-3 ${
        primary ? "bg-primary" : "bg-secondary"
      } ${disabled && !loading ? "opacity-50" : "active:opacity-75"}`}
    >
      {loading ? (
        <ActivityIndicator size="small" color={tint} />
      ) : (
        <Icon size={16} color={tint} />
      )}
      <Text
        className={`text-[15px] ${
          primary
            ? "font-sans-semibold text-primary-foreground"
            : "font-sans-medium text-foreground"
        }`}
      >
        {label}
      </Text>
    </Pressable>
  );
}

export function PullRequestTab({
  prView,
  isPending,
  isRefetching,
  error,
  notReady,
  busy,
  drafting,
  submittingPR,
  syncingPR,
  pushing,
  onRefresh,
  onDraft,
  onSubmitPR,
  onSyncPR,
  onPush,
}: {
  prView?: SessionPullRequestView;
  isPending: boolean;
  isRefetching: boolean;
  error: unknown;
  notReady: boolean;
  busy: boolean;
  drafting: boolean;
  submittingPR: boolean;
  syncingPR: boolean;
  pushing: boolean;
  onRefresh: () => void;
  onDraft: () => Promise<SessionPRDraft>;
  onSubmitPR: (input: {
    title: string;
    body?: string;
    base?: string;
    commit_message?: string;
    draft?: boolean;
  }) => Promise<void>;
  onSyncPR: () => void;
  onPush: (commitMessage?: string) => Promise<void>;
}) {
  const [titleInput, setTitleInput] = useState<string | null>(null);
  const [body, setBody] = useState("");
  const [baseInput, setBaseInput] = useState<string | null>(null);
  const [commitMessage, setCommitMessage] = useState("");
  const [draftMode, setDraftMode] = useState(false);

  const title = titleInput ?? prView?.pull_request?.title ?? "";
  const base =
    baseInput ?? prView?.pull_request?.base ?? prView?.base ?? "main";

  if (notReady) {
    return (
      <View className="flex-1 justify-center px-6">
        <EmptyState
          icon={GitPullRequest}
          title="Session not ready"
          message="Start the session before pushing or opening a pull request."
        />
      </View>
    );
  }

  if (isPending && !prView) {
    return (
      <View
        accessibilityLiveRegion="polite"
        className="flex-1 items-center justify-center gap-2"
      >
        <ActivityIndicator color={themeColors.primary} />
        <Text className="font-sans text-[13px] text-muted-foreground">
          Loading branch and pull request…
        </Text>
      </View>
    );
  }

  if (error && !prView) {
    return (
      <View className="flex-1 justify-center px-6">
        <EmptyState
          icon={GitPullRequest}
          title="Couldn't load the branch"
          message="The pull request status is unavailable right now."
          action={{ label: "Retry", onPress: onRefresh }}
        />
      </View>
    );
  }

  const handleGenerateDraft = async () => {
    try {
      const draft = await onDraft();
      setTitleInput(draft.title);
      setBody(draft.body);
      setBaseInput(draft.base || "main");
      setCommitMessage(draft.commit_message);
    } catch {
      // Error surfaced by parent snackbar.
    }
  };

  const pr = prView?.pull_request ?? null;
  const prStyle = pr ? pullRequestStyle(pr.state) : null;
  const canSubmit = !busy && title.trim().length > 0;

  return (
    <ScrollView
      className="flex-1"
      contentContainerStyle={{ paddingBottom: 40 }}
      keyboardShouldPersistTaps="handled"
      keyboardDismissMode="interactive"
      refreshControl={
        <RefreshControl
          refreshing={isRefetching}
          onRefresh={onRefresh}
          tintColor={themeColors.primary}
        />
      }
    >
      {error ? (
        <ListNotice
          inline
          title="Showing the last known status"
          message="The latest branch status couldn't be loaded."
          action={{ label: "Retry", onPress: onRefresh }}
        />
      ) : null}

      <SectionHeading title="Branch" />
      <View className="gap-1 px-4 py-2">
        <Text
          selectable
          className="font-mono text-[13px] leading-5 text-foreground"
        >
          {prView?.branch}
        </Text>
        <Text className="text-[13px] leading-5 text-muted-foreground">
          into{" "}
          <Text className="font-mono text-[13px] text-muted-foreground">
            {prView?.base || "main"}
          </Text>
        </Text>
        {prView?.has_uncommitted ? (
          <View className="mt-1 flex-row items-center gap-2">
            <StatusDot color={themeColors.statusQueued} />
            <Text className="font-sans-medium text-[13px] text-status-queued">
              Uncommitted changes
            </Text>
          </View>
        ) : null}
      </View>

      <SectionHeading
        title="Pull request"
        trailing={
          pr ? (
            syncingPR ? (
              <View
                accessible
                accessibilityLabel="Syncing pull request"
                className="h-9 w-9 items-center justify-center"
              >
                <ActivityIndicator
                  size="small"
                  color={themeColors.mutedForeground}
                />
              </View>
            ) : (
              <IconButton
                icon={RefreshCw}
                label="Sync pull request"
                onPress={onSyncPR}
              />
            )
          ) : null
        }
      />
      {pr && prStyle ? (
        <Pressable
          accessibilityRole="link"
          accessibilityLabel={`Pull request #${pr.number}, ${prStyle.label}: ${pr.title}`}
          accessibilityHint="Opens in the browser"
          onPress={() => void Linking.openURL(pr.url)}
          className="mx-4 min-h-16 flex-row items-center gap-3 py-3 active:opacity-60"
        >
          <View className="flex-1 gap-0.5">
            <Text
              numberOfLines={2}
              className="font-sans-medium text-[15px] leading-5 text-foreground"
            >
              {pr.title}
            </Text>
            <View className="flex-row items-center gap-1.5">
              <prStyle.icon size={13} color={prStyle.color} />
              <Text
                className="font-mono text-[13px] leading-5"
                style={{ color: prStyle.color }}
              >
                #{pr.number}
              </Text>
              <Text className="text-[13px] leading-5 capitalize text-muted-foreground">
                · {prStyle.label}
              </Text>
            </View>
          </View>
          <ArrowUpRight size={16} color={themeColors.mutedForeground} />
        </Pressable>
      ) : (
        <Text className="px-4 py-2 text-[13px] leading-5 text-muted-foreground">
          {prView?.git_connected
            ? "No pull request for this branch yet. Fill in the details below to open one."
            : "Connect a Git provider in your server dashboard to open pull requests."}
        </Text>
      )}

      <SectionHeading
        title={pr ? "Update" : "New pull request"}
        trailing={
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Auto-draft title and description"
            accessibilityState={{ disabled: busy, busy: drafting }}
            disabled={drafting || busy}
            onPress={() => void handleGenerateDraft()}
            hitSlop={4}
            className={`min-h-9 flex-row items-center gap-1.5 rounded-xl bg-secondary px-3 ${
              busy ? "opacity-50" : "active:opacity-75"
            }`}
          >
            {drafting ? (
              <ActivityIndicator size="small" color={themeColors.foreground} />
            ) : (
              <Sparkles size={14} color={themeColors.foreground} />
            )}
            <Text className="font-sans-medium text-[13px] text-foreground">
              {drafting ? "Drafting…" : "Auto-draft"}
            </Text>
          </Pressable>
        }
      />
      <View className="gap-4 px-4 pt-2">
        <Field
          label="Title"
          value={title}
          onChangeText={setTitleInput}
          placeholder="Summarize your changes"
        />
        <Field
          label="Description"
          value={body}
          onChangeText={setBody}
          placeholder="Optional"
          multiline
          textAlignVertical="top"
          minHeight={112}
        />
        <Field
          label="Base branch"
          mono
          value={base}
          onChangeText={setBaseInput}
          placeholder="main"
          autoCapitalize="none"
          autoCorrect={false}
        />
        <Field
          label="Commit message"
          value={commitMessage}
          onChangeText={setCommitMessage}
          placeholder="Optional"
        />

        {!pr ? (
          <Pressable
            accessibilityRole="switch"
            accessibilityState={{ checked: draftMode }}
            onPress={() => setDraftMode((v) => !v)}
            className="min-h-12 flex-row items-center gap-3 active:opacity-60"
          >
            <Text className="flex-1 font-sans-medium text-[15px] text-foreground">
              Open as draft
            </Text>
            <Switch
              accessible={false}
              importantForAccessibility="no"
              value={draftMode}
              onValueChange={setDraftMode}
              trackColor={{
                false: themeColors.secondary,
                true: themeColors.primary,
              }}
              thumbColor={themeColors.foreground}
            />
          </Pressable>
        ) : null}

        <View className="gap-2.5 pt-1">
          {busy ? (
            <Text
              accessibilityLiveRegion="polite"
              className="text-[13px] leading-5 text-muted-foreground"
            >
              Available when the agent finishes its current turn.
            </Text>
          ) : null}
          <ActionButton
            primary
            label={pr ? "Update pull request" : "Create pull request"}
            icon={GitPullRequest}
            loading={submittingPR}
            disabled={!canSubmit}
            onPress={() =>
              void onSubmitPR({
                title: title.trim(),
                body: body.trim() || undefined,
                base: base.trim() || undefined,
                commit_message: commitMessage.trim() || undefined,
                draft: draftMode,
              })
            }
          />
          <ActionButton
            label="Push branch only"
            icon={Upload}
            loading={pushing}
            disabled={busy}
            onPress={() => void onPush(commitMessage.trim() || undefined)}
          />
        </View>
      </View>

      {prView && prView.commits.length > 0 ? (
        <>
          <SectionHeading title="Commits" count={prView.commits.length} />
          {prView.commits.map((c, idx) => (
            <View key={`${c.hash}-${idx}`} className="mx-4">
              {idx > 0 ? <View className="h-px bg-border" /> : null}
              <View className="min-h-16 justify-center gap-0.5 py-3">
                <Text
                  numberOfLines={2}
                  className="font-sans-medium text-[15px] leading-5 text-foreground"
                >
                  {c.subject}
                </Text>
                <Text className="text-[13px] leading-5 text-muted-foreground">
                  <Text selectable className="font-mono text-[13px]">
                    {c.hash}
                  </Text>
                  {" · "}
                  {c.relative_time}
                  {c.base ? " · base" : ""}
                </Text>
              </View>
            </View>
          ))}
        </>
      ) : null}
    </ScrollView>
  );
}
