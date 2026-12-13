import { useQueryClient } from "@tanstack/react-query";
import * as Haptics from "expo-haptics";
import * as Linking from "expo-linking";
import { Stack, useFocusEffect, useRouter } from "expo-router";
import { AlertCircle, ArrowDown, RotateCw, X } from "lucide-react-native";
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
  BackHandler,
  KeyboardAvoidingView,
  Keyboard,
  ScrollView,
  Platform,
  Pressable,
  TextInput,
  View,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { BottomSheet } from "@/components/bottom-sheet";
import { ErrorSnackbar } from "@/components/error-snackbar";
import { OptionSheet, type Option } from "@/components/option-sheet";
import {
  SessionWelcome,
  SessionSwitcher,
  ReviewLink,
} from "./session-controls";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { isApiError } from "@/core/api";
import { useAuth } from "@/core/auth/auth-context";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";
import { EmptyState } from "@/features/projects/list-parts";

import { ChangesTab } from "./changes-tab";
import { ChatItemRow, PermissionCard, ToolGroup } from "./chat-items";
import { PullRequestTab } from "./pr-tab";
import { SessionHeader, type SessionView } from "./session-header";
import { SessionComposer } from "./session-composer";
import { activityRows, type ActivityRow } from "./activity";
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

type SessionMenuAction =
  "changes" | "activity" | "rename" | "star" | "restart" | "browser" | "delete";

function errorText(error: unknown, fallback: string): string {
  return isApiError(error) ? error.message : fallback;
}

export function SessionScreen({ sessionId }: { sessionId: string }) {
  const router = useRouter();
  const { session: authSession } = useAuth();
  const { settings } = useSettings();
  const haptics = settings.hapticsEnabled;

  const [path, setPath] = useState<SessionView[]>(["chat"]);
  const screen = path[path.length - 1];
  const cache = useQueryClient();
  const draftKey = useMemo(() => ["session-draft", sessionId], [sessionId]);
  const [draft, setDraft] = useState(
    () => cache.getQueryData<string>(draftKey) ?? "",
  );
  const saveDraft = (value: string) => {
    setDraft(value);
    cache.setQueryData(draftKey, value);
  };
  const [switching, setSwitching] = useState(false);
  const [compact, setCompact] = useState(true);
  const [search, setSearch] = useState<string | null>(null);
  const searchOpen = search !== null;
  const [lastRead, setLastRead] = useState<number | null>(null);
  const [message, setMessage] = useState<string | null>(null);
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
    screen === "changes" && session?.status === "ready",
  );
  const summary = useSessionChanges(
    sessionId,
    screen === "chat" && session?.status === "ready",
    false,
    busy,
  );
  const totals =
    changesQuery.dataUpdatedAt > summary.dataUpdatedAt
      ? changesQuery.data
      : summary.data;
  const pending = transcript.items.find((i) => i.permissionPending && i.itemId);
  const rows = useMemo(
    () => activityRows(transcript.items, search ?? "", compact),
    [transcript.items, search, compact],
  );
  const started = busy ? transcript.turnStartedAt : undefined;
  const prQuery = useSessionPullRequest(
    sessionId,
    screen === "pr" && session?.status === "ready",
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

  const listRef = useRef<FlatList<ActivityRow>>(null);

  const navigate = useCallback((next: SessionView) => {
    Keyboard.dismiss();
    setSearch(null);
    setLastRead(null);
    setPath((current) => (next === "chat" ? ["chat"] : [...current, next]));
  }, []);
  const goBack = useCallback(() => {
    Keyboard.dismiss();
    if (screen !== "chat") {
      setPath((current) => current.slice(0, -1));
    } else if (searchOpen) {
      setSearch(null);
    } else {
      router.back();
    }
  }, [router, screen, searchOpen]);
  useFocusEffect(
    useCallback(() => {
      if (screen === "chat" && !searchOpen) return;
      const sub = BackHandler.addEventListener("hardwareBackPress", () => {
        goBack();
        return true;
      });
      return () => sub.remove();
    }, [screen, searchOpen, goBack]),
  );

  // Anchor live chat to the newest item without estimating variable markdown heights.
  const inverted = !searchOpen && rows.length > 0;
  const displayedRows = useMemo(
    () => (inverted ? [...rows].reverse() : rows),
    [rows, inverted],
  );
  const itemCount = transcript.items.length;
  const jumpToLatest = useCallback(() => {
    setLastRead(null);
    listRef.current?.scrollToOffset({ offset: 0, animated: false });
  }, []);
  function appendDraft(text: string) {
    if (sendMessage.isPending) {
      setActionError("Wait for the current message to send.");
      return;
    }
    const value = draft ? draft + "\n" + text : text;
    if (value.length > 16384) {
      setActionError("That would exceed the message length limit.");
      return;
    }
    saveDraft(value);
    composerRef.current?.focus();
  }
  useEffect(() => {
    if (pending) Keyboard.dismiss();
  }, [pending]);

  const handleSend = useCallback(
    async (text: string) => {
      setActionError(null);
      jumpToLatest();
      try {
        await sendMessage.mutateAsync(text);
      } catch (err) {
        setActionError(errorText(err, "Couldn't send message."));
        throw err;
      }
    },
    [sendMessage, jumpToLatest],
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
        case "changes":
          navigate("changes");
          break;
        case "activity":
          setCompact((v) => !v);
          break;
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
    [
      session,
      authSession,
      updateSession,
      startSession,
      deleteSession,
      router,
      navigate,
    ],
  );

  const menuOptions = useMemo<readonly Option<SessionMenuAction>[]>(() => {
    if (!session) return [];
    return [
      ...(screen === "chat"
        ? [{ id: "changes" as const, label: "Review changes" }]
        : []),
      {
        id: "activity",
        label: compact ? "Expand tool activity" : "Group completed tools",
      },
      { id: "rename", label: "Rename session" },
      {
        id: "star",
        label: session.starred ? "Unstar session" : "Star session",
      },
      { id: "restart", label: "Restart sandbox" },
      { id: "browser", label: "Open in browser" },
      { id: "delete", label: "Delete session", destructive: true },
    ];
  }, [session, compact, screen]);

  const composerRef = useRef<React.ComponentRef<typeof TextInput>>(null);
  const snackbarMessage =
    actionError ??
    (loadError ? errorText(loadError, "Couldn't load transcript.") : null);

  return (
    <SafeAreaView
      edges={["top", "left", "right", "bottom"]}
      className="flex-1 bg-background"
    >
      <Stack.Screen
        options={{ gestureEnabled: screen === "chat" && !searchOpen }}
      />
      <View
        pointerEvents="none"
        style={{
          position: "absolute",
          top: 0,
          left: 0,
          right: 0,
          height: 300,
          backgroundImage: "linear-gradient(175deg, #1e1e24 0%, #10111400 96%)",
        }}
      />
      <SessionHeader
        session={session}
        screen={screen}
        busy={busy}
        started={started}
        pending={Boolean(pending)}
        reconnecting={streamState === "reconnecting"}
        cancelling={cancelTurn.isPending}
        search={search}
        matchCount={rows.length}
        onSearch={(value) => {
          setLastRead(null);
          setSearch(value);
        }}
        onBack={goBack}
        onSwitch={() => setSwitching(true)}
        onReview={() => navigate("pr")}
        onMenu={() => setMenuOpen(true)}
        onCancel={handleCancel}
        onReload={reload}
      />

      <KeyboardAvoidingView
        className="flex-1"
        behavior={Platform.OS === "ios" ? "padding" : undefined}
      >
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
          screen === "chat" ? (
            <>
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
                key={inverted ? "timeline" : "results"}
                inverted={inverted}
                data={displayedRows}
                maintainVisibleContentPosition={
                  inverted
                    ? { minIndexForVisible: 0, autoscrollToTopThreshold: 48 }
                    : undefined
                }
                keyboardShouldPersistTaps="handled"
                keyExtractor={(item) => item.id}
                contentContainerStyle={{
                  padding: 14,
                  gap: 8,
                  flexGrow: 1,
                }}
                keyboardDismissMode="interactive"
                onScroll={(ev) => {
                  if (!inverted) return;
                  const nearLatest = ev.nativeEvent.contentOffset.y < 48;
                  setLastRead((prev) =>
                    nearLatest ? null : (prev ?? itemCount),
                  );
                }}
                scrollEventThrottle={16}
                renderItem={({ item }) =>
                  item.kind === "group" ? (
                    <ToolGroup tools={item.tools} />
                  ) : (
                    <ChatItemRow
                      onMessage={setMessage}
                      item={item}
                      answeringPermission={replyPermission.isPending}
                      onReplyPermission={handleReplyPermission}
                    />
                  )
                }
                ListEmptyComponent={
                  search?.trim() ? (
                    <Text className="text-center py-6 text-muted-foreground">
                      No matches
                    </Text>
                  ) : loadingInitial ? (
                    <View className="flex-1 items-center justify-center">
                      <ActivityIndicator color={themeColors.primary} />
                    </View>
                  ) : (
                    <SessionWelcome
                      branch={session.branch}
                      ready={
                        !notReady &&
                        !busy &&
                        !sendMessage.isPending &&
                        !searchOpen &&
                        !draft
                      }
                      onChoose={appendDraft}
                    />
                  )
                }
              />

              {lastRead !== null && !searchOpen && (
                <Pressable
                  accessibilityRole="button"
                  onPress={jumpToLatest}
                  className="flex-row items-center justify-center self-center gap-2 px-4 rounded-full min-h-11 bg-secondary"
                >
                  <ArrowDown size={14} color={themeColors.primary} />
                  <Text className="text-sm text-primary">
                    {itemCount > lastRead
                      ? `${itemCount - lastRead} new · `
                      : ""}
                    Latest
                  </Text>
                </Pressable>
              )}
            </>
          ) : screen === "changes" ? (
            <ChangesTab
              onAsk={(path) =>
                appendDraft(`Regarding the changes in ${path}: `)
              }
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
              error={prQuery.error}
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
                  navigate("chat");
                } catch (err) {
                  setActionError(errorText(err, "Couldn't start PR workflow."));
                }
              }}
              onSyncPR={() => {
                setActionError(null);
                syncPR.mutate(undefined, {
                  onError: (err) =>
                    setActionError(
                      errorText(err, "Couldn't sync pull request."),
                    ),
                });
              }}
              onPush={async (commitMessage) => {
                setActionError(null);
                try {
                  await pushBranch.mutateAsync(commitMessage);
                  navigate("chat");
                } catch (err) {
                  setActionError(
                    errorText(err, "Couldn't start push workflow."),
                  );
                }
              }}
            />
          )
        ) : null}

        {screen === "chat" &&
        !pending &&
        !searchOpen &&
        !notReady &&
        totals?.file_count ? (
          <ReviewLink changes={totals} onPress={() => navigate("changes")} />
        ) : null}
        {session &&
          (pending ? (
            <ScrollView
              key={pending.id}
              style={{ maxHeight: "42%", flexGrow: 0 }}
              keyboardShouldPersistTaps="handled"
              className="px-3"
            >
              <PermissionCard
                item={pending}
                answering={replyPermission.isPending}
                onReply={handleReplyPermission}
              />
            </ScrollView>
          ) : (
            screen !== "pr" &&
            !(screen === "chat" && searchOpen) && (
              <SessionComposer
                inputRef={composerRef}
                text={draft}
                setText={saveDraft}
                reviewing={screen === "changes"}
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
            )
          ))}
      </KeyboardAvoidingView>
      {switching && (
        <SessionSwitcher
          current={sessionId}
          close={() => setSwitching(false)}
        />
      )}
      {message !== null && (
        <BottomSheet close={() => setMessage(null)}>
          <Text className="py-3 text-xs text-muted-foreground">
            Select text to copy
          </Text>
          <ScrollView style={{ maxHeight: 240 }}>
            <Text selectable className="text-foreground">
              {message}
            </Text>
          </ScrollView>
          <HStack className="gap-2 py-3">
            {["Quote", "Reuse"].map((action) => (
              <Pressable
                key={action}
                className="min-h-11 flex-1 items-center justify-center bg-secondary rounded-xl"
                onPress={() => {
                  appendDraft(
                    action === "Quote"
                      ? message.replace(/^/gm, "> ") + "\n"
                      : message,
                  );
                  setMessage(null);
                  setSearch(null);
                }}
              >
                <Text className="text-primary">{action}</Text>
              </Pressable>
            ))}
          </HStack>
        </BottomSheet>
      )}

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
