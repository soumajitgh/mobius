import * as Haptics from "expo-haptics";
import * as Linking from "expo-linking";
import { useRouter } from "expo-router";
import {
  AlertCircle,
  ChevronLeft,
  EllipsisVertical,
  MessageSquare,
  RotateCw,
  X,
} from "lucide-react-native";
import React, {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  ActivityIndicator,
  Alert,
  FlatList,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  TextInput,
  View,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { BottomSheet } from "@/components/bottom-sheet";
import { ErrorSnackbar } from "@/components/error-snackbar";
import { IconButton } from "@/components/icon-button";
import { OptionSheet, type Option } from "@/components/option-sheet";
import { SegmentedControl } from "@/components/segmented-control";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { isApiError } from "@/core/api";
import { useAuth } from "@/core/auth/auth-context";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";
import { EmptyState } from "@/features/projects/list-parts";
import { sessionState, StatusDot } from "@/features/projects/status";

import { ChangesTab } from "./changes-tab";
import { ChatItemRow } from "./chat-items";
import { PullRequestTab } from "./pr-tab";
import { SessionComposer } from "./session-composer";
import type { ChatItem } from "./transcript";
import {
  useCancelTurn,
  useDeleteSession,
  useDraftPullRequest,
  useLLMProfiles,
  usePushBranch,
  useReplyPermission,
  useSendMessage,
  useSession,
  useSessionChanges,
  useSessionPullRequest,
  useSessionStream,
  useStartSession,
  useSubmitPullRequest,
  useSyncPullRequest,
  useUpdateSession,
} from "./use-session";

type SessionTab = "chat" | "changes" | "pr";
type SessionMenuAction = "rename" | "star" | "restart" | "browser" | "delete";

function errorText(error: unknown, fallback: string): string {
  return isApiError(error) ? error.message : fallback;
}

export function SessionScreen({ sessionId }: { sessionId: string }) {
  const router = useRouter();
  const { session: authSession } = useAuth();
  const { settings } = useSettings();
  const haptics = settings.hapticsEnabled;

  const [tab, setTab] = useState<SessionTab>("chat");
  const [menuOpen, setMenuOpen] = useState(false);
  const [renameOpen, setRenameOpen] = useState(false);
  const [renameDraft, setRenameDraft] = useState("");
  const [actionError, setActionError] = useState<string | null>(null);

  const sessionQuery = useSession(sessionId);
  const profilesQuery = useLLMProfiles();
  const { transcript, streamState, loadingInitial, loadError, reload } =
    useSessionStream(sessionId);

  const session = sessionQuery.data;
  const busy = Boolean(session?.busy || transcript.running);
  const notReady = session ? session.status !== "ready" : false;

  const changesQuery = useSessionChanges(
    sessionId,
    tab === "changes" && session?.status === "ready",
  );
  const prQuery = useSessionPullRequest(
    sessionId,
    tab === "pr" && session?.status === "ready",
  );

  const sendMessage = useSendMessage(sessionId);
  const cancelTurn = useCancelTurn(sessionId);
  const replyPermission = useReplyPermission(sessionId);
  const updateSession = useUpdateSession(sessionId);
  const startSession = useStartSession(sessionId);
  const deleteSession = useDeleteSession(sessionId);
  const draftPR = useDraftPullRequest(sessionId);
  const submitPR = useSubmitPullRequest(sessionId);
  const syncPR = useSyncPullRequest(sessionId);
  const pushBranch = usePushBranch(sessionId);

  const listRef = useRef<FlatList<ChatItem>>(null);
  const stickToBottom = useRef(true);

  const itemCount = transcript.items.length;
  const lastTextLen =
    transcript.items[transcript.items.length - 1]?.text.length ?? 0;

  useEffect(() => {
    if (tab !== "chat" || !stickToBottom.current || itemCount === 0) return;
    const timer = setTimeout(() => {
      listRef.current?.scrollToEnd({ animated: false });
    }, 30);
    return () => clearTimeout(timer);
  }, [tab, itemCount, lastTextLen]);

  const handleSend = useCallback(
    async (text: string) => {
      setActionError(null);
      stickToBottom.current = true;
      try {
        await sendMessage.mutateAsync(text);
      } catch (err) {
        setActionError(errorText(err, "Couldn't send message."));
        throw err;
      }
    },
    [sendMessage],
  );

  const handleCancel = useCallback(() => {
    setActionError(null);
    cancelTurn.mutate(undefined, {
      onError: (err) => setActionError(errorText(err, "Couldn't stop turn.")),
    });
  }, [cancelTurn]);

  const handleReplyPermission = useCallback(
    (itemId: string, optionId: string) => {
      setActionError(null);
      if (haptics) {
        void Haptics.selectionAsync().catch(() => undefined);
      }
      replyPermission.mutate(
        { itemId, optionId },
        {
          onError: (err) =>
            setActionError(errorText(err, "Couldn't answer permission.")),
        },
      );
    },
    [replyPermission, haptics],
  );

  const handleMenuAction = useCallback(
    (action: SessionMenuAction) => {
      if (!session) return;
      switch (action) {
        case "rename":
          setRenameDraft(session.title);
          setRenameOpen(true);
          break;
        case "star":
          updateSession.mutate(
            { starred: !session.starred },
            {
              onError: (err) =>
                setActionError(errorText(err, "Couldn't update session.")),
            },
          );
          break;
        case "restart":
          startSession.mutate(undefined, {
            onError: (err) =>
              setActionError(errorText(err, "Couldn't restart session.")),
          });
          break;
        case "browser":
          if (authSession) {
            const path = `/web/projects/${encodeURIComponent(session.project_id)}/sessions/${encodeURIComponent(session.id)}`;
            void Linking.openURL(
              new URL(path, authSession.serverUrl).href,
            ).catch(() => undefined);
          }
          break;
        case "delete":
          Alert.alert(
            "Delete session?",
            "This stops any running turn and removes the session's sandbox and workspace.",
            [
              { text: "Cancel", style: "cancel" },
              {
                text: "Delete",
                style: "destructive",
                onPress: () => {
                  deleteSession.mutate(undefined, {
                    onSuccess: () => router.back(),
                    onError: (err) =>
                      setActionError(
                        errorText(err, "Couldn't delete session."),
                      ),
                  });
                },
              },
            ],
          );
          break;
      }
    },
    [session, authSession, updateSession, startSession, deleteSession, router],
  );

  const menuOptions = useMemo<readonly Option<SessionMenuAction>[]>(() => {
    if (!session) return [];
    return [
      { id: "rename", label: "Rename session" },
      {
        id: "star",
        label: session.starred ? "Unstar session" : "Star session",
      },
      { id: "restart", label: "Restart sandbox" },
      { id: "browser", label: "Open in browser" },
      { id: "delete", label: "Delete session", destructive: true },
    ];
  }, [session]);

  const prNumber = session?.pull_request?.number;
  const tabOptions = useMemo(
    () =>
      [
        { id: "chat", label: "Chat" },
        {
          id: "changes",
          label: "Changes",
          count: changesQuery.data?.file_count,
        },
        {
          id: "pr",
          label: prNumber ? `PR #${prNumber}` : "PR",
        },
      ] as const,
    [changesQuery.data?.file_count, prNumber],
  );

  const state = session
    ? sessionState({ ...session, busy })
    : {
        label: "Loading",
        color: themeColors.mutedForeground,
        filled: false,
        pulse: false,
      };

  const snackbarMessage =
    actionError ??
    (loadError ? errorText(loadError, "Couldn't load transcript.") : null);

  return (
    <SafeAreaView
      edges={["top", "left", "right"]}
      className="flex-1 bg-background"
    >
      {/* Top Bar */}
      <HStack className="min-h-14 items-center gap-1 border-b border-border px-2 py-1.5">
        <IconButton
          icon={ChevronLeft}
          label="Back"
          onPress={() => router.back()}
        />
        <View className="flex-1 px-1">
          <HStack className="items-center gap-2">
            <StatusDot
              color={state.color}
              filled={state.filled}
              pulse={state.pulse}
            />
            <Text
              numberOfLines={1}
              className="flex-1 font-sans-semibold text-[15px] text-foreground"
            >
              {session?.title || "Session"}
            </Text>
          </HStack>
          <HStack className="mt-0.5 items-center gap-2">
            {session?.project_name ? (
              <Text
                numberOfLines={1}
                className="shrink font-sans text-[12px] text-muted-foreground"
              >
                {session.project_name}
              </Text>
            ) : null}
            {streamState === "reconnecting" ? (
              <Text className="font-mono text-[11px] text-status-queued">
                · Reconnecting…
              </Text>
            ) : session?.harness ? (
              <Text
                numberOfLines={1}
                className="font-mono text-[11px] text-muted-foreground/80"
              >
                · {session.harness}
              </Text>
            ) : null}
          </HStack>
        </View>
        <IconButton
          icon={EllipsisVertical}
          label="Session actions"
          onPress={() => setMenuOpen(true)}
        />
      </HStack>

      {/* Tabs */}
      <SegmentedControl
        options={tabOptions}
        value={tab}
        onChange={setTab}
        hapticsEnabled={haptics}
      />

      {/* Body */}
      {sessionQuery.isPending && !session ? (
        <View className="flex-1 items-center justify-center">
          <ActivityIndicator color={themeColors.primary} />
        </View>
      ) : sessionQuery.isError && !session ? (
        <View className="flex-1 justify-center px-6">
          <EmptyState
            icon={AlertCircle}
            title="Session unavailable"
            message={errorText(
              sessionQuery.error,
              "Could not load this session.",
            )}
            action={{
              label: "Retry",
              onPress: () => void sessionQuery.refetch(),
            }}
          />
        </View>
      ) : session ? (
        tab === "chat" ? (
          <KeyboardAvoidingView
            className="flex-1"
            behavior={Platform.OS === "ios" ? "padding" : undefined}
          >
            {session.status === "starting" ? (
              <HStack className="items-center gap-2.5 border-b border-border bg-card px-4 py-2.5">
                <ActivityIndicator
                  size="small"
                  color={themeColors.statusQueued}
                />
                <Text className="flex-1 font-sans text-[13px] text-muted-foreground">
                  Preparing workspace and starting harness…
                </Text>
              </HStack>
            ) : session.status === "failed" ? (
              <HStack className="items-center justify-between gap-3 border-b border-destructive/30 bg-destructive/10 px-4 py-2.5">
                <Text
                  numberOfLines={2}
                  className="flex-1 font-sans text-[12px] text-destructive"
                >
                  {session.last_error || "The session failed to start."}
                </Text>
                <Pressable
                  accessibilityRole="button"
                  disabled={startSession.isPending}
                  onPress={() => handleMenuAction("restart")}
                  className="flex-row items-center gap-1.5 rounded-lg bg-destructive px-3 py-1.5 active:opacity-80"
                >
                  <RotateCw size={13} color={themeColors.foreground} />
                  <Text className="font-sans-medium text-[12px] text-foreground">
                    Restart
                  </Text>
                </Pressable>
              </HStack>
            ) : null}

            <FlatList
              ref={listRef}
              data={transcript.items}
              keyExtractor={(item) => item.id}
              contentContainerStyle={{
                padding: 14,
                gap: 12,
                flexGrow: 1,
              }}
              keyboardDismissMode="interactive"
              onScroll={(ev) => {
                const { contentOffset, contentSize, layoutMeasurement } =
                  ev.nativeEvent;
                const distanceFromBottom =
                  contentSize.height -
                  (contentOffset.y + layoutMeasurement.height);
                stickToBottom.current = distanceFromBottom < 80;
              }}
              scrollEventThrottle={100}
              renderItem={({ item }) => (
                <ChatItemRow
                  item={item}
                  answeringPermission={replyPermission.isPending}
                  onReplyPermission={handleReplyPermission}
                />
              )}
              ListEmptyComponent={
                loadingInitial ? (
                  <View className="flex-1 items-center justify-center">
                    <ActivityIndicator color={themeColors.primary} />
                  </View>
                ) : (
                  <View className="flex-1 justify-center px-6">
                    <EmptyState
                      icon={MessageSquare}
                      title="Ready to code"
                      message="Send a prompt below to start working in this session's sandbox."
                    />
                  </View>
                )
              }
            />

            <SessionComposer
              session={session}
              profiles={profilesQuery.data?.profiles ?? []}
              busy={busy}
              sending={sendMessage.isPending}
              cancelling={cancelTurn.isPending}
              hapticsEnabled={haptics}
              onSend={handleSend}
              onCancel={handleCancel}
              onChangeProfile={(profileId) => {
                setActionError(null);
                updateSession.mutate(
                  { profile_id: profileId },
                  {
                    onError: (err) =>
                      setActionError(
                        errorText(err, "Couldn't switch model profile."),
                      ),
                  },
                );
              }}
              onChangeApproval={(approval) => {
                setActionError(null);
                updateSession.mutate(
                  { approval },
                  {
                    onError: (err) =>
                      setActionError(
                        errorText(err, "Couldn't change approval mode."),
                      ),
                  },
                );
              }}
            />
          </KeyboardAvoidingView>
        ) : tab === "changes" ? (
          <ChangesTab
            changes={changesQuery.data}
            isPending={changesQuery.isPending}
            isRefetching={changesQuery.isRefetching}
            error={changesQuery.error}
            notReady={notReady}
            onRefresh={() => void changesQuery.refetch()}
          />
        ) : (
          <PullRequestTab
            prView={prQuery.data}
            isPending={prQuery.isPending}
            isRefetching={prQuery.isRefetching}
            notReady={notReady}
            busy={busy}
            drafting={draftPR.isPending}
            submittingPR={submitPR.isPending}
            syncingPR={syncPR.isPending}
            pushing={pushBranch.isPending}
            onRefresh={() => void prQuery.refetch()}
            onDraft={async () => {
              setActionError(null);
              try {
                return await draftPR.mutateAsync();
              } catch (err) {
                setActionError(errorText(err, "Couldn't generate PR draft."));
                throw err;
              }
            }}
            onSubmitPR={async (input) => {
              setActionError(null);
              try {
                await submitPR.mutateAsync(input);
                setTab("chat");
              } catch (err) {
                setActionError(errorText(err, "Couldn't start PR workflow."));
              }
            }}
            onSyncPR={() => {
              setActionError(null);
              syncPR.mutate(undefined, {
                onError: (err) =>
                  setActionError(errorText(err, "Couldn't sync pull request.")),
              });
            }}
            onPush={async (commitMessage) => {
              setActionError(null);
              try {
                await pushBranch.mutateAsync(commitMessage);
                setTab("chat");
              } catch (err) {
                setActionError(errorText(err, "Couldn't start push workflow."));
              }
            }}
          />
        )
      ) : null}

      <OptionSheet
        isOpen={menuOpen}
        onClose={() => setMenuOpen(false)}
        title={session?.title || "Session"}
        options={menuOptions}
        onChange={handleMenuAction}
        hapticsEnabled={haptics}
      />

      {renameOpen ? (
        <BottomSheet close={() => setRenameOpen(false)}>
          <View className="min-h-14 flex-row items-center justify-between">
            <Text className="font-sans-semibold text-lg text-foreground">
              Rename session
            </Text>
            <Pressable
              accessibilityRole="button"
              accessibilityLabel="Cancel"
              className="h-11 w-11 items-center justify-center"
              onPress={() => setRenameOpen(false)}
            >
              <X size={19} color={themeColors.foreground} />
            </Pressable>
          </View>
          <TextInput
            value={renameDraft}
            onChangeText={setRenameDraft}
            autoFocus
            maxLength={80}
            placeholder="Session title"
            placeholderTextColor={themeColors.mutedForeground}
            className="mb-4 rounded-xl border border-border bg-background px-3.5 py-3 font-sans text-[15px] text-foreground"
          />
          <Pressable
            accessibilityRole="button"
            disabled={!renameDraft.trim() || updateSession.isPending}
            onPress={() => {
              const title = renameDraft.trim();
              if (!title) return;
              setRenameOpen(false);
              updateSession.mutate(
                { title },
                {
                  onError: (err) =>
                    setActionError(errorText(err, "Couldn't rename session.")),
                },
              );
            }}
            className={`min-h-12 items-center justify-center rounded-xl bg-primary ${
              !renameDraft.trim() ? "opacity-50" : "active:opacity-80"
            }`}
          >
            <Text className="font-sans-semibold text-[15px] text-primary-foreground">
              Save
            </Text>
          </Pressable>
        </BottomSheet>
      ) : null}

      <ErrorSnackbar
        message={snackbarMessage}
        onRetry={loadError ? () => void reload() : undefined}
        onDismiss={() => setActionError(null)}
      />
    </SafeAreaView>
  );
}
