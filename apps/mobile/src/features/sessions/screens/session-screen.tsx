import { SessionMenu } from "../components/session-menu";
import { Timeline } from "../conversation/timeline";
import { useCommandSuggestions } from "../composer/use-command-suggestions";
import { useSessionBrowser } from "../browser/use-session-browser";
import { useImageUploads } from "../files/use-image-uploads";
import { modelKeys } from "@/features/models";
import { useQueryClient } from "@tanstack/react-query";
import * as Haptics from "expo-haptics";
import { Stack, useFocusEffect, useRouter } from "expo-router";
import { AlertCircle } from "lucide-react-native";
import React, {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  ActivityIndicator,
  BackHandler,
  KeyboardAvoidingView,
  Keyboard,
  ScrollView,
  Platform,
  Pressable,
  TextInput,
  View,
} from "react-native";
import {
  SafeAreaView,
  useSafeAreaInsets,
} from "react-native-safe-area-context";

import { BottomSheet } from "@/shared/components/bottom-sheet";
import { ErrorSnackbar } from "@/shared/components/error-snackbar";
import { SessionSwitcher, ReviewLink } from "../components/session-controls";

import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { isApiError } from "@/core/api";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";
import { EmptyState } from "@/shared/components/list-parts";

import { BrowserDock, BrowserViewer } from "../browser/browser-dock";
import { ChangesTab } from "../review/changes-tab";
import { PermissionCard } from "../conversation/chat-items";
import { CommandsSheet } from "../composer/commands-sheet";
import { FilePickerSheet } from "../files/file-picker-sheet";
import type { WorkspaceReference } from "../files/file-tree-model";
import { ImagePreviewModal } from "../files/image-preview-modal";
import { PullRequestTab } from "../review/pr-tab";
import { SessionHeader, type SessionView } from "../components/session-header";
import { SessionComposer } from "../composer/session-composer";
import { useTimeline } from "../conversation/use-timeline";
import type {
  SessionAttachment,
  SessionCommand,
} from "../conversation/transcript";
import {
  useCancelTurn,
  useDraftPullRequest,
  usePushBranch,
  useReplyPermission,
  useSendMessage,
  sessionKeys,
  useSession,
  useSessionChanges,
  useSessionCommands,
  useSessionFiles,
  useSessionPullRequest,
  useSessionStream,
  useStartSession,
  useSubmitPullRequest,
  useSyncPullRequest,
  useUpdateSession,
} from "../hooks/use-session";

function errorText(error: unknown, fallback: string): string {
  return isApiError(error) ? error.message : fallback;
}

export function SessionScreen({ sessionId }: { sessionId: string }) {
  const router = useRouter();
  const { settings } = useSettings();
  const haptics = settings.hapticsEnabled;

  const [path, setPath] = useState<SessionView[]>(["chat"]);
  const screen = path[path.length - 1];
  const cache = useQueryClient();
  const draftKey = useMemo(() => ["session-draft", sessionId], [sessionId]);
  const [draft, setDraft] = useState(
    () => cache.getQueryData<string>(draftKey) ?? "",
  );
  const saveDraft = useCallback(
    (value: string) => {
      setDraft(value);
      cache.setQueryData(draftKey, value);
    },
    [cache, draftKey],
  );
  const [switching, setSwitching] = useState(false);
  const [compact, setCompact] = useState(true);
  const [search, setSearch] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [references, setReferences] = useState<WorkspaceReference[]>([]);
  const { pendingImages, setPendingImages, handleTakePhoto, handlePickPhotos } =
    useImageUploads(sessionId, setActionError);
  const [filePickerOpen, setFilePickerOpen] = useState(false);
  const [commandsOpen, setCommandsOpen] = useState(false);

  const [previewImage, setPreviewImage] = useState<SessionAttachment | null>(
    null,
  );

  const sessionQuery = useSession(sessionId);
  const { transcript, streamState, loadingInitial, loadError, reload } =
    useSessionStream(sessionId);

  const session = sessionQuery.data;
  const insets = useSafeAreaInsets();
  const busy = Boolean(session?.lifecycle === "working" || transcript.running);
  const isReady = Boolean(
    session &&
    session.lifecycle !== "starting" &&
    session.lifecycle !== "failed",
  );
  const notReady = session ? !isReady : false;

  const changesQuery = useSessionChanges(
    sessionId,
    screen === "changes" && isReady,
  );
  const summary = useSessionChanges(
    sessionId,
    screen === "chat" && isReady,
    false,
    busy,
  );
  const totals =
    changesQuery.dataUpdatedAt > summary.dataUpdatedAt
      ? changesQuery.data
      : summary.data;
  const pending = transcript.items.find((i) => i.permissionPending && i.itemId);
  const timeline = useTimeline(transcript.items, search, compact);
  const { setLastRead, jumpToLatest, searchOpen } = timeline;
  const started = busy ? transcript.turnStartedAt : undefined;
  const prQuery = useSessionPullRequest(sessionId, screen === "pr" && isReady);
  const commandsQuery = useSessionCommands(sessionId, isReady);
  const filesQuery = useSessionFiles(sessionId, filePickerOpen && isReady);

  const sendMessage = useSendMessage(sessionId);

  const cancelTurn = useCancelTurn(sessionId);
  const replyPermission = useReplyPermission(sessionId);
  const updateSession = useUpdateSession(sessionId);
  const startSession = useStartSession(sessionId);
  const draftPR = useDraftPullRequest(sessionId);
  const submitPR = useSubmitPullRequest(sessionId);
  const syncPR = useSyncPullRequest(sessionId);
  const pushBranch = usePushBranch(sessionId);

  // The browser preview: shown on the chat while the browser runs, until
  // dismissed; a dismissal lasts until the browser restarts.
  const {
    browserDocked,
    browserOpen,
    browser,
    keyboardOpen,
    browserAction,
    setBrowserOpen,
    setBrowserDismissed,
  } = useSessionBrowser(
    sessionId,
    Boolean(session?.browser_running),
    screen,
    searchOpen,
    transcript,
  );
  const navigate = useCallback(
    (next: SessionView) => {
      Keyboard.dismiss();
      setSearch(null);
      setLastRead(null);
      setPath((current) => (next === "chat" ? ["chat"] : [...current, next]));
    },
    [setLastRead],
  );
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

  const {
    commandUsage,
    commands,
    rankingContext,
    commandSuggestions,
    trackCommandUsage,
    transcriptTools,
  } = useCommandSuggestions(
    session,
    commandsQuery,
    transcript,
    totals?.file_count ?? 0,
    draft,
  );
  const latestTurnIdRef = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!transcript.running) {
      latestTurnIdRef.current = undefined;
    }
  }, [transcript.running]);

  const handleSend = useCallback(
    async ({
      text,
      references: refs,
      attachmentIds,
    }: {
      text: string;
      references: WorkspaceReference[];
      attachmentIds: string[];
    }) => {
      setActionError(null);
      jumpToLatest();
      try {
        const turn = await sendMessage.mutateAsync({
          text: text || undefined,
          references: refs.length > 0 ? refs : undefined,
          attachment_ids: attachmentIds.length > 0 ? attachmentIds : undefined,
        });
        latestTurnIdRef.current = turn.id;
        const slashMatch = /^\/([^\s]+)/.exec(text);
        if (slashMatch) {
          const matched = commands.find(
            (c) => c.name.toLowerCase() === slashMatch[1].toLowerCase(),
          );
          if (matched) trackCommandUsage(matched.name);
        }
        saveDraft("");
        setReferences([]);
        setPendingImages([]);
      } catch (err) {
        if (isApiError(err) && err.code === "profile_required") {
          void cache.invalidateQueries({
            queryKey: sessionKeys.detail(sessionId),
          });
          void cache.invalidateQueries({ queryKey: modelKeys.llmProfiles() });
          setActionError("Choose another model to continue.");
        } else setActionError(errorText(err, "Couldn't send message."));
        throw err;
      }
    },
    [
      sendMessage,
      setPendingImages,
      jumpToLatest,
      commands,
      trackCommandUsage,
      saveDraft,
      cache,
      sessionId,
    ],
  );

  const handleSelectCommand = useCallback(
    (command: SessionCommand, runNow: boolean) => {
      trackCommandUsage(command.name);
      if (runNow) {
        void handleSend({
          text: `/${command.name}`,
          references,
          attachmentIds: pendingImages
            .map((p) => p.attachment?.id)
            .filter((id): id is string => Boolean(id)),
        }).catch(() => undefined);
        return;
      }
      saveDraft(`/${command.name} `);
      setTimeout(() => composerRef.current?.focus(), 60);
    },
    [trackCommandUsage, handleSend, references, pendingImages, saveDraft],
  );

  const handleCancel = useCallback(() => {
    const turnId = transcript.activeTurnId ?? latestTurnIdRef.current;
    if (!turnId) {
      setActionError("No active turn to stop.");
      return;
    }
    setActionError(null);
    cancelTurn.mutate(turnId, {
      onError: (err) => setActionError(errorText(err, "Couldn't stop turn.")),
    });
  }, [cancelTurn, transcript.activeTurnId]);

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

  const composerRef = useRef<React.ComponentRef<typeof TextInput>>(null);
  const snackbarMessage =
    actionError ??
    (loadError ? errorText(loadError, "Couldn't load transcript.") : null);

  return (
    <SafeAreaView
      edges={["top", "left", "right", "bottom"]}
      className="flex-1 bg-background"
    >
      {session &&
        !pending &&
        !keyboardOpen &&
        screen !== "pr" &&
        !(screen === "chat" && searchOpen) && (
          <View
            pointerEvents="none"
            style={{
              position: "absolute",
              bottom: 0,
              left: 0,
              right: 0,
              height: insets.bottom,
              backgroundColor: themeColors.card,
            }}
          />
        )}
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
          backgroundImage: `linear-gradient(175deg, ${themeColors.card} 0%, ${themeColors.background}00 96%)`,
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
        matchCount={timeline.displayedRows.length}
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
            <Timeline
              session={session}
              restarting={startSession.isPending}
              onRestart={() =>
                startSession.mutate(undefined, {
                  onError: (err) =>
                    setActionError(errorText(err, "Couldn't restart session.")),
                })
              }
              timeline={timeline}
              setMessage={setMessage}
              setPreviewImage={setPreviewImage}
              answering={replyPermission.isPending}
              handleReplyPermission={handleReplyPermission}
              loadingInitial={loadingInitial}
              ready={
                !notReady &&
                !busy &&
                !sendMessage.isPending &&
                !searchOpen &&
                !draft
              }
              appendDraft={appendDraft}
            />
          ) : screen === "changes" ? (
            <ChangesTab
              onAsk={(path) => {
                setReferences((prev) =>
                  prev.some((r) => r.kind === "file" && r.path === path)
                    ? prev
                    : [...prev, { path, kind: "file" }],
                );
                navigate("chat");
                setTimeout(() => composerRef.current?.focus(), 60);
              }}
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
        {browserDocked ? (
          <BrowserDock
            view={browser.view}
            streamState={browser.streamState}
            action={browserAction}
            onOpen={() => {
              Keyboard.dismiss();
              setBrowserOpen(true);
            }}
            onDismiss={() => setBrowserDismissed(true)}
          />
        ) : null}
        <BrowserViewer
          open={browserOpen}
          view={browser.view}
          streamState={browser.streamState}
          action={browserAction}
          onClose={() => setBrowserOpen(false)}
        />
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
                references={references}
                onRemoveReference={(target) =>
                  setReferences((prev) =>
                    prev.filter(
                      (r) =>
                        !(r.kind === target.kind && r.path === target.path),
                    ),
                  )
                }
                images={pendingImages}
                onRemoveImage={(localId) =>
                  setPendingImages((prev) =>
                    prev.filter((img) => img.localId !== localId),
                  )
                }
                commands={commands}
                commandSuggestions={commandSuggestions}
                commandsLoading={commandsQuery.isPending}
                commandsFailed={commandsQuery.isError}
                reviewing={screen === "changes"}
                session={session}
                busy={busy}
                sending={sendMessage.isPending}
                cancelling={cancelTurn.isPending}
                hapticsEnabled={haptics}
                onOpenFilePicker={() => setFilePickerOpen(true)}
                onOpenCommands={() => setCommandsOpen(true)}
                onSelectCommand={(command) =>
                  handleSelectCommand(command, false)
                }
                onPickPhotos={handlePickPhotos}
                onTakePhoto={handleTakePhoto}
                onSend={handleSend}
                onCancel={handleCancel}
                onChangeProfile={(profileId) => {
                  setActionError(null);
                  updateSession.mutate(
                    { profile_id: profileId },
                    {
                      onError: (err) =>
                        setActionError(
                          errorText(err, "Couldn't switch models."),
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

      <SessionMenu
        sessionId={sessionId}
        session={session}
        screen={screen}
        menuOpen={menuOpen}
        setMenuOpen={setMenuOpen}
        compact={compact}
        setCompact={setCompact}
        haptics={haptics}
        setActionError={setActionError}
        setBrowserOpen={setBrowserOpen}
        navigate={navigate}
        updateSession={updateSession}
        startSession={startSession}
      />
      {session && rankingContext ? (
        <>
          <FilePickerSheet
            isOpen={filePickerOpen}
            onClose={() => setFilePickerOpen(false)}
            files={filesQuery.data?.items ?? []}
            truncated={filesQuery.data?.truncated}
            isPending={filesQuery.isPending}
            error={filesQuery.error}
            onRetry={() => void filesQuery.refetch()}
            transcriptTools={transcriptTools}
            changedFiles={totals?.files ?? []}
            selected={references}
            hapticsEnabled={haptics}
            onConfirm={setReferences}
          />

          <CommandsSheet
            isOpen={commandsOpen}
            onClose={() => setCommandsOpen(false)}
            commands={commands}
            usage={commandUsage}
            rankingContext={rankingContext}
            isPending={commandsQuery.isPending}
            error={commandsQuery.error}
            canRunImmediately={
              isReady &&
              !busy &&
              !sendMessage.isPending &&
              draft.trim().length === 0
            }
            hapticsEnabled={haptics}
            onRetry={() => void commandsQuery.refetch()}
            onSelectCommand={handleSelectCommand}
          />
        </>
      ) : null}

      <ImagePreviewModal
        attachment={previewImage}
        onClose={() => setPreviewImage(null)}
      />

      <ErrorSnackbar
        message={snackbarMessage}
        onRetry={loadError ? () => void reload() : undefined}
        onDismiss={() => setActionError(null)}
      />
    </SafeAreaView>
  );
}
