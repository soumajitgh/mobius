import * as Linking from "expo-linking";
import { useRouter } from "expo-router";
import { X } from "lucide-react-native";
import React, { useCallback, useMemo, useState } from "react";
import { Alert, Keyboard, Pressable, TextInput, View } from "react-native";

import { TaskComposer } from "@/features/tasks";
import { BottomSheet } from "@/shared/components/bottom-sheet";
import { OptionSheet, type Option } from "@/shared/components/option-sheet";

import { Text } from "@/shared/ui/text";
import { isApiError } from "@/core/api";
import { useAuth } from "@/core/auth/auth-context";
import { themeColors } from "@/core/theme/tokens";

import { type SessionView } from "../components/session-header";
import {
  useDeleteSession,
  useStartSession,
  useUpdateSession,
} from "../hooks/use-session";

import type { Session } from "../conversation/transcript";
type SessionMenuAction =
  | "queue"
  | "changes"
  | "watch"
  | "activity"
  | "rename"
  | "star"
  | "restart"
  | "browser"
  | "delete";

function errorText(error: unknown, fallback: string): string {
  return isApiError(error) ? error.message : fallback;
}

export function SessionMenu({
  sessionId,
  session,
  screen,
  menuOpen,
  setMenuOpen,
  compact,
  setCompact,
  haptics,
  setActionError,
  setBrowserOpen,
  navigate,
  updateSession,
  startSession,
}: {
  sessionId: string;
  session: Session | undefined;
  screen: SessionView;
  menuOpen: boolean;
  setMenuOpen: (value: boolean) => void;
  compact: boolean;
  setCompact: React.Dispatch<React.SetStateAction<boolean>>;
  haptics: boolean;
  setActionError: (message: string | null) => void;
  setBrowserOpen: (value: boolean) => void;
  navigate: (view: SessionView) => void;
  updateSession: ReturnType<typeof useUpdateSession>;
  startSession: ReturnType<typeof useStartSession>;
}) {
  const router = useRouter();
  const { session: authSession } = useAuth();
  const deleteSession = useDeleteSession(sessionId);
  const [queueOpen, setQueueOpen] = useState(false);
  const [renameOpen, setRenameOpen] = useState(false);
  const [renameDraft, setRenameDraft] = useState("");
  const handleMenuAction = useCallback(
    (action: SessionMenuAction) => {
      if (!session) return;
      switch (action) {
        case "queue":
          setQueueOpen(true);
          break;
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
        case "watch":
          Keyboard.dismiss();
          setBrowserOpen(true);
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
      setActionError,
      setCompact,
      setBrowserOpen,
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
      ...(session.lifecycle !== "starting" &&
      session.lifecycle !== "failed" &&
      session.profile_id
        ? [{ id: "queue" as const, label: "Queue a follow-up" }]
        : []),
      ...(screen === "chat"
        ? [{ id: "changes" as const, label: "Review changes" }]
        : []),
      ...(session.browser_running
        ? [{ id: "watch" as const, label: "Watch the agent's browser" }]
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

  return (
    <>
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

      {queueOpen && session && (
        <TaskComposer
          initial={session}
          close={() => setQueueOpen(false)}
          queued={() => {
            setQueueOpen(false);
            Alert.alert("Added to queue", "Track this follow-up in Tasks.");
          }}
        />
      )}
    </>
  );
}
