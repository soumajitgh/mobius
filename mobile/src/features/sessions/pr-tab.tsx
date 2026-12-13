import * as Linking from "expo-linking";
import {
  ArrowUpRight,
  GitBranch,
  GitCommitHorizontal,
  GitPullRequest,
  RefreshCw,
  Sparkles,
  Upload,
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
} from "react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { EmptyState } from "@/features/projects/list-parts";
import { PullRequestMark } from "@/features/projects/status";

import type { SessionPRDraft, SessionPullRequestView } from "./transcript";

export function PullRequestTab({
  prView,
  isPending,
  isRefetching,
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
      <View className="flex-1 items-center justify-center gap-2">
        <ActivityIndicator color={themeColors.primary} />
        <Text className="font-sans text-[13px] text-muted-foreground">
          Loading branch & PR status…
        </Text>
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

  return (
    <ScrollView
      className="flex-1"
      contentContainerStyle={{ padding: 14, gap: 12, paddingBottom: 40 }}
      keyboardShouldPersistTaps="handled"
      refreshControl={
        <RefreshControl
          refreshing={isRefetching}
          onRefresh={onRefresh}
          tintColor={themeColors.primary}
        />
      }
    >
      {/* Branch & Existing PR Card */}
      <View className="gap-3 rounded-2xl border border-border bg-card p-3.5">
        <HStack className="items-center justify-between gap-2">
          <HStack className="flex-1 items-center gap-2">
            <GitBranch size={15} color={themeColors.primary} />
            <Text
              numberOfLines={1}
              className="flex-1 font-mono text-[12px] text-foreground"
            >
              {prView?.branch} → {prView?.base || "main"}
            </Text>
          </HStack>
          {prView?.has_uncommitted ? (
            <View className="rounded-md bg-status-queued/15 px-2 py-0.5">
              <Text className="font-mono text-[10px] text-status-queued">
                UNCOMMITTED
              </Text>
            </View>
          ) : null}
        </HStack>

        {pr ? (
          <View className="gap-2.5 rounded-xl border border-border bg-background p-3">
            <HStack className="items-center justify-between gap-2">
              <PullRequestMark pr={pr} />
              <HStack className="items-center gap-2">
                <Pressable
                  accessibilityRole="button"
                  disabled={syncingPR}
                  onPress={onSyncPR}
                  className="h-8 w-8 items-center justify-center rounded-lg border border-border bg-card active:opacity-75"
                >
                  {syncingPR ? (
                    <ActivityIndicator
                      size="small"
                      color={themeColors.foreground}
                    />
                  ) : (
                    <RefreshCw size={14} color={themeColors.foreground} />
                  )}
                </Pressable>
                <Pressable
                  accessibilityRole="button"
                  onPress={() => void Linking.openURL(pr.url)}
                  className="h-8 flex-row items-center gap-1 rounded-lg bg-secondary px-2.5 active:opacity-75"
                >
                  <Text className="font-sans-medium text-[12px] text-foreground">
                    Open
                  </Text>
                  <ArrowUpRight size={13} color={themeColors.foreground} />
                </Pressable>
              </HStack>
            </HStack>
            <Text className="font-sans-medium text-[14px] text-foreground">
              {pr.title}
            </Text>
          </View>
        ) : (
          <Text className="font-sans text-[12px] text-muted-foreground">
            {prView?.git_connected
              ? "No pull request opened for this branch yet."
              : "Connect a Git provider in your server dashboard to open pull requests."}
          </Text>
        )}
      </View>

      {/* Pull Request Form */}
      <View className="gap-3 rounded-2xl border border-border bg-card p-3.5">
        <HStack className="items-center justify-between">
          <Text className="font-sans-semibold text-[15px] text-foreground">
            {pr ? "Update Pull Request" : "Create Pull Request"}
          </Text>
          <Pressable
            accessibilityRole="button"
            disabled={drafting || busy}
            onPress={() => void handleGenerateDraft()}
            className="min-h-8 flex-row items-center gap-1.5 rounded-lg border border-border bg-secondary px-2.5 py-1 active:opacity-75"
          >
            {drafting ? (
              <ActivityIndicator size="small" color={themeColors.primary} />
            ) : (
              <Sparkles size={13} color={themeColors.primary} />
            )}
            <Text className="font-sans-medium text-[12px] text-foreground">
              Auto-draft
            </Text>
          </Pressable>
        </HStack>

        <View className="gap-1.5">
          <Text className="font-sans-medium text-[12px] text-muted-foreground">
            Title
          </Text>
          <TextInput
            value={title}
            onChangeText={setTitleInput}
            placeholder="Summarize your changes"
            placeholderTextColor={themeColors.mutedForeground}
            className="rounded-xl border border-border bg-background px-3 py-2.5 font-sans text-[14px] text-foreground"
          />
        </View>

        <View className="gap-1.5">
          <Text className="font-sans-medium text-[12px] text-muted-foreground">
            Description
          </Text>
          <TextInput
            value={body}
            onChangeText={setBody}
            placeholder="Optional pull request description"
            placeholderTextColor={themeColors.mutedForeground}
            multiline
            textAlignVertical="top"
            style={{ minHeight: 80 }}
            className="rounded-xl border border-border bg-background px-3 py-2.5 font-sans text-[14px] text-foreground"
          />
        </View>

        <HStack className="gap-2.5">
          <View className="flex-1 gap-1.5">
            <Text className="font-sans-medium text-[12px] text-muted-foreground">
              Base branch
            </Text>
            <TextInput
              value={base}
              onChangeText={setBaseInput}
              placeholder="main"
              placeholderTextColor={themeColors.mutedForeground}
              className="rounded-xl border border-border bg-background px-3 py-2 font-mono text-[13px] text-foreground"
            />
          </View>
          <View className="flex-1 gap-1.5">
            <Text className="font-sans-medium text-[12px] text-muted-foreground">
              Commit message
            </Text>
            <TextInput
              value={commitMessage}
              onChangeText={setCommitMessage}
              placeholder="Optional"
              placeholderTextColor={themeColors.mutedForeground}
              className="rounded-xl border border-border bg-background px-3 py-2 font-sans text-[13px] text-foreground"
            />
          </View>
        </HStack>

        {!pr ? (
          <HStack className="items-center justify-between py-0.5">
            <Text className="font-sans text-[13px] text-foreground">
              Open as draft PR
            </Text>
            <Switch
              value={draftMode}
              onValueChange={setDraftMode}
              trackColor={{
                false: themeColors.secondary,
                true: themeColors.primary,
              }}
            />
          </HStack>
        ) : null}

        <HStack className="gap-2.5 pt-1">
          <Pressable
            accessibilityRole="button"
            disabled={pushing || busy}
            onPress={() => void onPush(commitMessage.trim() || undefined)}
            className={`min-h-11 flex-1 flex-row items-center justify-center gap-2 rounded-xl border border-border bg-secondary px-3 ${
              pushing || busy ? "opacity-50" : "active:opacity-75"
            }`}
          >
            {pushing ? (
              <ActivityIndicator size="small" color={themeColors.foreground} />
            ) : (
              <Upload size={15} color={themeColors.foreground} />
            )}
            <Text className="font-sans-medium text-[13px] text-foreground">
              Push branch
            </Text>
          </Pressable>

          <Pressable
            accessibilityRole="button"
            disabled={submittingPR || busy || !title.trim()}
            onPress={() =>
              void onSubmitPR({
                title: title.trim(),
                body: body.trim() || undefined,
                base: base.trim() || undefined,
                commit_message: commitMessage.trim() || undefined,
                draft: draftMode,
              })
            }
            className={`min-h-11 flex-1 flex-row items-center justify-center gap-2 rounded-xl bg-primary px-3 ${
              submittingPR || busy || !title.trim()
                ? "opacity-50"
                : "active:opacity-80"
            }`}
          >
            {submittingPR ? (
              <ActivityIndicator
                size="small"
                color={themeColors.primaryForeground}
              />
            ) : (
              <GitPullRequest size={15} color={themeColors.primaryForeground} />
            )}
            <Text className="font-sans-semibold text-[13px] text-primary-foreground">
              {pr ? "Update PR" : "Create PR"}
            </Text>
          </Pressable>
        </HStack>
      </View>

      {/* Commit Timeline */}
      {prView && prView.commits.length > 0 ? (
        <View className="gap-2 rounded-2xl border border-border bg-card p-3.5">
          <HStack className="items-center gap-2">
            <GitCommitHorizontal
              size={15}
              color={themeColors.mutedForeground}
            />
            <Text className="font-sans-semibold text-[14px] text-foreground">
              Commits
            </Text>
          </HStack>
          <View className="gap-2">
            {prView.commits.map((c, idx) => (
              <HStack
                key={`${c.hash}-${idx}`}
                className="items-start justify-between gap-2 border-t border-border/60 pt-2"
              >
                <View className="flex-1 gap-0.5">
                  <Text
                    numberOfLines={2}
                    className="font-sans text-[13px] text-foreground"
                  >
                    {c.subject}
                  </Text>
                  <HStack className="items-center gap-2">
                    <Text className="font-mono text-[11px] text-primary">
                      {c.hash}
                    </Text>
                    {c.base ? (
                      <Text className="font-mono text-[10px] text-muted-foreground">
                        base
                      </Text>
                    ) : null}
                  </HStack>
                </View>
                <Text className="font-sans text-[11px] text-muted-foreground">
                  {c.relative_time}
                </Text>
              </HStack>
            ))}
          </View>
        </View>
      ) : null}
    </ScrollView>
  );
}
