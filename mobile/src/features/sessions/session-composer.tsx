import * as Haptics from "expo-haptics";
import {
  ArrowUp,
  ChevronDown,
  Cpu,
  Shield,
  ShieldCheck,
  Square,
} from "lucide-react-native";
import React, { useState } from "react";
import { ActivityIndicator, Pressable, TextInput, View } from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";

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
  const insets = useSafeAreaInsets();
  const [text, setText] = useState("");
  const [profileSheetOpen, setProfileSheetOpen] = useState(false);
  const [approvalSheetOpen, setApprovalSheetOpen] = useState(false);

  const ready = session.status === "ready";
  const trimmed = text.trim();
  const canSend = ready && !busy && !sending && trimmed.length > 0;

  const activeProfile = profiles.find((p) => p.id === session.profile_id);
  const profileLabel = activeProfile
    ? activeProfile.name || activeProfile.model
    : session.profile_id || "Model";

  const profileOptions: Option<string>[] = profiles.map((p) => ({
    id: p.id,
    label: `${p.name} · ${p.model}${p.is_default ? " (default)" : ""}`,
  }));

  const handleSend = async () => {
    if (!canSend) return;
    const payload = trimmed;
    setText("");
    if (hapticsEnabled) {
      void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(
        () => undefined,
      );
    }
    try {
      await onSend(payload);
    } catch {
      // Restore draft if sending failed so user doesn't lose text.
      setText(payload);
    }
  };

  const placeholder =
    session.status === "starting"
      ? "Starting session sandbox…"
      : session.status === "failed"
        ? "Session failed — restart to chat"
        : busy
          ? "Agent is working…"
          : "Message Mobius…";

  return (
    <View
      className="border-t border-border bg-background px-3 pt-2"
      style={{ paddingBottom: Math.max(insets.bottom, 10) }}
    >
      <View className="rounded-2xl border border-border bg-card px-3 pt-2.5 pb-2">
        <TextInput
          value={text}
          onChangeText={setText}
          placeholder={placeholder}
          placeholderTextColor={themeColors.mutedForeground}
          multiline
          editable={ready && !busy}
          maxLength={16384}
          textAlignVertical="top"
          style={{
            color: themeColors.foreground,
            maxHeight: 120,
            minHeight: 36,
            fontSize: 15,
            lineHeight: 21,
            fontFamily: "Geist_400Regular",
          }}
        />

        <HStack className="mt-2 items-center justify-between gap-2">
          <HStack className="flex-1 items-center gap-1.5">
            <Pressable
              accessibilityRole="button"
              accessibilityLabel="Switch model profile"
              disabled={busy || profiles.length === 0}
              onPress={() => setProfileSheetOpen(true)}
              className={`min-h-8 max-w-[60%] flex-row items-center gap-1.5 rounded-lg border border-border bg-secondary/70 px-2.5 py-1 ${
                busy || profiles.length === 0
                  ? "opacity-50"
                  : "active:opacity-75"
              }`}
            >
              <Cpu size={13} color={themeColors.mutedForeground} />
              <Text
                numberOfLines={1}
                className="shrink font-sans-medium text-[12px] text-foreground"
              >
                {profileLabel}
              </Text>
              <ChevronDown size={12} color={themeColors.mutedForeground} />
            </Pressable>

            <Pressable
              accessibilityRole="button"
              accessibilityLabel="Change approval mode"
              disabled={busy}
              onPress={() => setApprovalSheetOpen(true)}
              className={`min-h-8 flex-row items-center gap-1 rounded-lg border border-border bg-secondary/70 px-2.5 py-1 ${
                busy ? "opacity-50" : "active:opacity-75"
              }`}
            >
              {session.approval === "ask" ? (
                <Shield size={13} color={themeColors.statusQueued} />
              ) : (
                <ShieldCheck size={13} color={themeColors.statusReady} />
              )}
              <Text className="font-sans-medium text-[12px] text-foreground">
                {session.approval === "ask" ? "Ask" : "Auto"}
              </Text>
            </Pressable>
          </HStack>

          {busy ? (
            <Pressable
              accessibilityRole="button"
              accessibilityLabel="Stop turn"
              disabled={cancelling}
              onPress={() => {
                if (hapticsEnabled) {
                  void Haptics.impactAsync(
                    Haptics.ImpactFeedbackStyle.Medium,
                  ).catch(() => undefined);
                }
                onCancel();
              }}
              className="h-9 w-9 items-center justify-center rounded-xl border border-destructive/40 bg-destructive/15 active:opacity-75"
            >
              {cancelling ? (
                <ActivityIndicator
                  size="small"
                  color={themeColors.destructive}
                />
              ) : (
                <Square
                  size={14}
                  color={themeColors.destructive}
                  fill={themeColors.destructive}
                />
              )}
            </Pressable>
          ) : (
            <Pressable
              accessibilityRole="button"
              accessibilityLabel="Send message"
              disabled={!canSend}
              onPress={() => void handleSend()}
              className={`h-9 w-9 items-center justify-center rounded-xl ${
                canSend ? "bg-primary active:opacity-80" : "bg-secondary"
              }`}
            >
              {sending ? (
                <ActivityIndicator
                  size="small"
                  color={themeColors.primaryForeground}
                />
              ) : (
                <ArrowUp
                  size={18}
                  color={
                    canSend
                      ? themeColors.primaryForeground
                      : themeColors.mutedForeground
                  }
                />
              )}
            </Pressable>
          )}
        </HStack>
      </View>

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
        options={APPROVAL_OPTIONS}
        value={session.approval}
        onChange={onChangeApproval}
        hapticsEnabled={hapticsEnabled}
      />
    </View>
  );
}
