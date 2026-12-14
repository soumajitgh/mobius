import * as Haptics from "expo-haptics";
import {
  ArrowUp,
  ChevronDown,
  Cpu,
  Shield,
  ShieldCheck,
  Square,
} from "lucide-react-native";
import React, { useEffect, useState } from "react";
import {
  ActivityIndicator,
  Keyboard,
  Pressable,
  TextInput,
  View,
} from "react-native";

import { OptionSheet, type Option } from "@/components/option-sheet";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";

import type { LLMProfile, Session } from "./transcript";

const APPROVAL_OPTIONS: readonly Option<"auto" | "ask">[] = [
  { id: "auto", label: "Auto — run tools without asking" },
  { id: "ask", label: "Ask — confirm commands & edits" },
];

export function SessionComposer({
  session,
  inputRef,
  text,
  setText,
  reviewing,
  profiles,
  busy,
  sending,
  cancelling,
  hapticsEnabled,
  onSend,
  onCancel,
  onChangeProfile,
  onChangeApproval,
}: {
  session: Session;
  inputRef: React.RefObject<React.ComponentRef<typeof TextInput> | null>;
  text: string;
  setText: (text: string) => void;
  reviewing: boolean;
  profiles: readonly LLMProfile[];
  busy: boolean;
  sending: boolean;
  cancelling: boolean;
  hapticsEnabled: boolean;
  onSend: (text: string) => Promise<void> | void;
  onCancel: () => void;
  onChangeProfile: (profileId: string) => void;
  onChangeApproval: (approval: "auto" | "ask") => void;
}) {
  const [focused, setFocused] = useState(false);
  const [profileSheetOpen, setProfileSheetOpen] = useState(false);
  const [approvalSheetOpen, setApprovalSheetOpen] = useState(false);

  useEffect(() => {
    const hide = Keyboard.addListener("keyboardDidHide", () =>
      inputRef.current?.blur(),
    );
    return () => hide.remove();
  }, [inputRef]);

  const ready = session.status === "ready";
  const trimmed = text.trim();
  const canSend = ready && !busy && !sending && trimmed.length > 0;

  const activeProfile = profiles.find((p) => p.id === session.profile_id);
  const profileLabel = activeProfile
    ? activeProfile.name || activeProfile.model
    : session.profile_id || "Model";

  // A session keeps its harness, so offer only the profiles and approval
  // policies that harness can run.
  const profileOptions: Option<string>[] = profiles
    .filter((p) => p.harnesses.includes(session.harness_kind))
    .map((p) => ({
      id: p.id,
      label: `${p.name} · ${p.model}${p.is_default ? " (default)" : ""}`,
    }));
  const approvalOptions =
    session.harness_kind === "codex"
      ? APPROVAL_OPTIONS.filter((o) => o.id === "auto")
      : APPROVAL_OPTIONS;

  const handleSend = async () => {
    if (!canSend) return;
    const payload = trimmed;

    if (hapticsEnabled) {
      void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(
        () => undefined,
      );
    }
    try {
      await onSend(payload);
      setText("");
    } catch {
      // Keep the draft while the screen displays the error.
    }
  };

  const placeholder =
    session.status === "starting"
      ? "Starting session sandbox…"
      : session.status === "failed"
        ? "Session failed — restart to chat"
        : busy
          ? "Draft a follow-up…"
          : reviewing
            ? "Ask about this diff…"
            : "Message Mobius…";

  return (
    <View
      className="mx-3 mt-2 rounded-[24px] border bg-card px-2 pb-1.5 pt-1"
      style={{
        marginBottom: 10,
        backgroundImage: "linear-gradient(155deg, #23242a 0%, #1b1c21 72%)",
        borderColor: focused ? themeColors.primary + "99" : themeColors.input,
      }}
    >
      <TextInput
        ref={inputRef}
        accessibilityLabel={reviewing ? "Ask about the diff" : "Message Mobius"}
        value={text}
        onChangeText={setText}
        onFocus={() => setFocused(true)}
        onBlur={() => setFocused(false)}
        placeholder={placeholder}
        placeholderTextColor={themeColors.mutedForeground}
        selectionColor={themeColors.primary}
        multiline
        editable={ready && !sending}
        maxLength={16384}
        textAlignVertical="center"
        style={{
          color: themeColors.foreground,
          paddingHorizontal: 9,
          paddingVertical: 10,
          minHeight: 44,
          maxHeight: 130,
          fontSize: 16,
          lineHeight: 22,
          fontFamily: "Geist_400Regular",
        }}
      />
      <HStack className="items-center gap-1">
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`Model profile: ${profileLabel}`}
          disabled={busy || profiles.length === 0}
          onPress={() => setProfileSheetOpen(true)}
          className="min-h-11 shrink flex-row items-center gap-1.5 px-2 active:opacity-60"
        >
          <Cpu size={15} color={themeColors.mutedForeground} />
          <Text
            numberOfLines={1}
            ellipsizeMode="middle"
            className="shrink font-sans-medium text-[13px] text-foreground"
          >
            {profileLabel}
          </Text>
          <ChevronDown size={13} color={themeColors.mutedForeground} />
        </Pressable>
        <View className="h-4 w-px bg-input" />
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`Tool approval: ${session.approval}`}
          disabled={busy}
          onPress={() => setApprovalSheetOpen(true)}
          className="min-h-11 flex-row items-center gap-1.5 px-2 active:opacity-60"
        >
          {session.approval === "ask" ? (
            <Shield size={15} color={themeColors.statusQueued} />
          ) : (
            <ShieldCheck size={15} color={themeColors.statusReady} />
          )}
          <Text className="font-sans-medium text-[13px] text-foreground">
            {session.approval === "ask" ? "Ask" : "Auto"}
          </Text>
          <ChevronDown size={13} color={themeColors.mutedForeground} />
        </Pressable>
        <View className="grow" />
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={busy ? "Stop turn" : "Send message"}
          disabled={busy ? cancelling : !canSend}
          onPress={() => {
            if (!busy) {
              void handleSend();
              return;
            }
            if (hapticsEnabled)
              void Haptics.impactAsync(
                Haptics.ImpactFeedbackStyle.Medium,
              ).catch(() => undefined);
            onCancel();
          }}
          className="h-11 w-11 items-center justify-center active:opacity-70"
        >
          <View
            className={`h-10 w-10 rounded-full items-center justify-center ${canSend || busy ? "bg-primary" : "bg-input"}`}
          >
            {(busy ? cancelling : sending) ? (
              <ActivityIndicator size="small" color={themeColors.foreground} />
            ) : busy ? (
              <Square
                size={15}
                fill={themeColors.primaryForeground}
                color={themeColors.primaryForeground}
              />
            ) : (
              <ArrowUp
                size={21}
                strokeWidth={2.4}
                color={
                  canSend
                    ? themeColors.primaryForeground
                    : themeColors.mutedForeground
                }
              />
            )}
          </View>
        </Pressable>
      </HStack>

      <OptionSheet
        isOpen={profileSheetOpen}
        onClose={() => setProfileSheetOpen(false)}
        title="Model profile"
        options={profileOptions}
        value={session.profile_id}
        onChange={onChangeProfile}
        hapticsEnabled={hapticsEnabled}
      />

      <OptionSheet
        isOpen={approvalSheetOpen}
        onClose={() => setApprovalSheetOpen(false)}
        title="Tool approval"
        options={approvalOptions}
        value={session.approval}
        onChange={onChangeApproval}
        hapticsEnabled={hapticsEnabled}
      />
    </View>
  );
}
