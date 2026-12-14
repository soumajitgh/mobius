import * as Haptics from "expo-haptics";
import {
  AlertCircle,
  ArrowUp,
  Camera,
  ChevronDown,
  Cpu,
  FileCode2,
  Folder,
  FolderSearch,
  Image as ImageIcon,
  Plus,
  Shield,
  ShieldCheck,
  Slash,
  Square,
  X,
} from "lucide-react-native";
import React, { useEffect, useMemo, useState } from "react";
import {
  ActivityIndicator,
  Image,
  Keyboard,
  Pressable,
  ScrollView,
  TextInput,
  View,
} from "react-native";

import { BottomSheet } from "@/components/bottom-sheet";
import { OptionSheet, type Option } from "@/components/option-sheet";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { themeColors } from "@/core/theme/tokens";

import type { WorkspaceReference } from "./file-tree-model";
import type {
  LLMProfile,
  Session,
  SessionAttachment,
  SessionCommand,
} from "./transcript";

export type PendingImage = {
  localId: string;
  localUri: string;
  attachment?: SessionAttachment;
  uploading: boolean;
  error?: string;
};

const APPROVAL_OPTIONS: readonly Option<"auto" | "ask">[] = [
  { id: "auto", label: "Auto — run tools without asking" },
  { id: "ask", label: "Ask — confirm commands & edits" },
];

export function SessionComposer({
  session,
  inputRef,
  text,
  setText,
  references,
  onRemoveReference,
  images,
  onRemoveImage,
  commands,
  reviewing,
  profiles,
  busy,
  sending,
  cancelling,
  hapticsEnabled,
  onOpenFilePicker,
  onOpenCommands,
  onPickPhotos,
  onTakePhoto,
  onSend,
  onCancel,
  onChangeProfile,
  onChangeApproval,
}: {
  session: Session;
  inputRef: React.RefObject<React.ComponentRef<typeof TextInput> | null>;
  text: string;
  setText: (text: string) => void;
  references: readonly WorkspaceReference[];
  onRemoveReference: (ref: WorkspaceReference) => void;
  images: readonly PendingImage[];
  onRemoveImage: (localId: string) => void;
  commands: readonly SessionCommand[];
  reviewing: boolean;
  profiles: readonly LLMProfile[];
  busy: boolean;
  sending: boolean;
  cancelling: boolean;
  hapticsEnabled: boolean;
  onOpenFilePicker: () => void;
  onOpenCommands: () => void;
  onPickPhotos: () => void;
  onTakePhoto: () => void;
  onSend: (payload: {
    text: string;
    references: WorkspaceReference[];
    attachmentIds: string[];
  }) => Promise<void> | void;
  onCancel: () => void;
  onChangeProfile: (profileId: string) => void;
  onChangeApproval: (approval: "auto" | "ask") => void;
}) {
  const [focused, setFocused] = useState(false);
  const [profileSheetOpen, setProfileSheetOpen] = useState(false);
  const [approvalSheetOpen, setApprovalSheetOpen] = useState(false);
  const [attachSheetOpen, setAttachSheetOpen] = useState(false);

  useEffect(() => {
    const hide = Keyboard.addListener("keyboardDidHide", () =>
      inputRef.current?.blur(),
    );
    return () => hide.remove();
  }, [inputRef]);

  const ready = session.status === "ready";
  const trimmed = text.trim();
  const uploadingAny = images.some((img) => img.uploading);
  const failedAny = images.some((img) => Boolean(img.error));
  const readyImageIds = images
    .map((img) => img.attachment?.id)
    .filter((id): id is string => Boolean(id));
  const hasPayload =
    trimmed.length > 0 || references.length > 0 || readyImageIds.length > 0;
  const canSend =
    ready && !busy && !sending && !uploadingAny && !failedAny && hasPayload;

  const imageSupported =
    session.prompt_capabilities === undefined
      ? true
      : session.prompt_capabilities.image;
  const maxImagesReached = images.length >= 4;

  const activeCommandHint = useMemo(() => {
    if (!text.startsWith("/")) return null;
    const match = /^\/([^\s]+)(?:\s|$)/.exec(text);
    if (!match) return null;
    const cmdName = match[1].toLowerCase();
    const cmd = commands.find((c) => c.name.toLowerCase() === cmdName);
    if (!cmd?.input_hint) return null;
    return { name: cmd.name, hint: cmd.input_hint };
  }, [text, commands]);

  const activeProfile = profiles.find((p) => p.id === session.profile_id);
  const profileLabel = activeProfile
    ? activeProfile.name || activeProfile.model
    : session.profile_id || "Model";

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

    if (hapticsEnabled) {
      void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(
        () => undefined,
      );
    }
    try {
      await onSend({
        text: trimmed,
        references: [...references],
        attachmentIds: readyImageIds,
      });
    } catch {
      // Keep the draft and attachments while the screen displays the error.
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

  const hasTray = references.length > 0 || images.length > 0;
  const totalAttachments = references.length + images.length;

  return (
    <View
      className="mx-3 mt-2 rounded-[24px] border bg-card px-2 pb-1.5 pt-1"
      style={{
        marginBottom: 10,
        backgroundImage: "linear-gradient(155deg, #23242a 0%, #1b1c21 72%)",
        borderColor: focused ? themeColors.primary + "99" : themeColors.input,
      }}
    >
      {hasTray ? (
        <ScrollView
          horizontal
          showsHorizontalScrollIndicator={false}
          keyboardShouldPersistTaps="handled"
          contentContainerStyle={{
            paddingHorizontal: 8,
            paddingTop: 8,
            paddingBottom: 2,
            gap: 8,
            alignItems: "center",
          }}
        >
          {images.map((img) => (
            <View
              key={img.localId}
              className="relative h-14 w-14 overflow-hidden rounded-xl border border-border bg-secondary"
            >
              <Image
                source={{ uri: img.localUri }}
                resizeMode="cover"
                className="h-full w-full"
              />
              {img.uploading ? (
                <View className="absolute inset-0 items-center justify-center bg-black/55">
                  <ActivityIndicator size="small" color={themeColors.primary} />
                </View>
              ) : img.error ? (
                <View className="absolute inset-0 items-center justify-center bg-destructive/75">
                  <AlertCircle size={18} color={themeColors.foreground} />
                </View>
              ) : null}
              <Pressable
                accessibilityRole="button"
                accessibilityLabel="Remove image"
                hitSlop={6}
                onPress={() => onRemoveImage(img.localId)}
                className="absolute right-1 top-1 h-5 w-5 items-center justify-center rounded-full bg-black/75 active:opacity-70"
              >
                <X size={11} color={themeColors.foreground} />
              </Pressable>
            </View>
          ))}

          {references.map((ref) => {
            const label = ref.path.split("/").pop() || ref.path;
            const isDir = ref.kind === "directory";
            return (
              <HStack
                key={`${ref.kind}:${ref.path}`}
                className="min-h-9 max-w-[220px] items-center gap-1.5 rounded-xl border border-border bg-secondary/90 pl-2.5 pr-1"
              >
                {isDir ? (
                  <Folder size={13} color={themeColors.statusQueued} />
                ) : (
                  <FileCode2 size={13} color={themeColors.mutedForeground} />
                )}
                <Text
                  numberOfLines={1}
                  ellipsizeMode="middle"
                  className="shrink font-mono text-[12px] text-foreground"
                >
                  {label}
                  {isDir ? "/" : ""}
                </Text>
                <Pressable
                  accessibilityRole="button"
                  accessibilityLabel={`Remove ${ref.path}`}
                  hitSlop={6}
                  onPress={() => onRemoveReference(ref)}
                  className="h-7 w-7 items-center justify-center rounded-lg active:opacity-60"
                >
                  <X size={12} color={themeColors.mutedForeground} />
                </Pressable>
              </HStack>
            );
          })}
        </ScrollView>
      ) : null}

      {activeCommandHint ? (
        <HStack className="items-center gap-1.5 px-2.5 pt-1.5">
          <Text className="font-mono text-[11px] text-primary">
            /{activeCommandHint.name}
          </Text>
          <Text
            numberOfLines={1}
            className="flex-1 font-mono text-[11px] text-muted-foreground"
          >
            {activeCommandHint.hint}
          </Text>
        </HStack>
      ) : null}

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
      <HStack className="items-center gap-0.5">
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={
            totalAttachments > 0
              ? `Attach files or images (${totalAttachments} attached)`
              : "Attach files or images"
          }
          disabled={!ready || sending}
          onPress={() => {
            Keyboard.dismiss();
            if (hapticsEnabled) {
              void Haptics.selectionAsync().catch(() => undefined);
            }
            setAttachSheetOpen(true);
          }}
          className={`relative h-11 w-10 items-center justify-center rounded-full active:opacity-60 ${
            !ready || sending ? "opacity-40" : ""
          }`}
        >
          <Plus size={19} color={themeColors.foreground} />
          {totalAttachments > 0 ? (
            <View className="absolute right-0.5 top-1.5 min-w-[16px] items-center justify-center rounded-full bg-primary px-1">
              <Text className="font-mono-semibold text-[10px] text-primary-foreground">
                {totalAttachments}
              </Text>
            </View>
          ) : null}
        </Pressable>

        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Slash commands"
          disabled={!ready || sending}
          onPress={() => {
            Keyboard.dismiss();
            if (hapticsEnabled) {
              void Haptics.selectionAsync().catch(() => undefined);
            }
            onOpenCommands();
          }}
          className={`h-11 w-10 items-center justify-center rounded-full active:opacity-60 ${
            !ready || sending ? "opacity-40" : ""
          }`}
        >
          <Slash size={16} color={themeColors.mutedForeground} />
        </Pressable>

        <View className="h-4 w-px bg-input" />

        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`Model profile: ${profileLabel}`}
          disabled={busy || profiles.length === 0}
          onPress={() => setProfileSheetOpen(true)}
          className="min-h-11 shrink flex-row items-center gap-1 px-1.5 active:opacity-60"
        >
          <Cpu size={14} color={themeColors.mutedForeground} />
          <Text
            numberOfLines={1}
            ellipsizeMode="middle"
            className="shrink font-sans-medium text-[12px] text-foreground"
          >
            {profileLabel}
          </Text>
          <ChevronDown size={12} color={themeColors.mutedForeground} />
        </Pressable>
        <View className="h-4 w-px bg-input" />
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`Tool approval: ${session.approval}`}
          disabled={busy}
          onPress={() => setApprovalSheetOpen(true)}
          className="min-h-11 flex-row items-center gap-1 px-1.5 active:opacity-60"
        >
          {session.approval === "ask" ? (
            <Shield size={14} color={themeColors.statusQueued} />
          ) : (
            <ShieldCheck size={14} color={themeColors.statusReady} />
          )}
          <Text className="font-sans-medium text-[12px] text-foreground">
            {session.approval === "ask" ? "Ask" : "Auto"}
          </Text>
          <ChevronDown size={12} color={themeColors.mutedForeground} />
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
            className={`h-10 w-10 items-center justify-center rounded-full ${canSend || busy ? "bg-primary" : "bg-input"}`}
          >
            {(busy ? cancelling : sending || uploadingAny) ? (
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

      {attachSheetOpen ? (
        <BottomSheet close={() => setAttachSheetOpen(false)}>
          <View className="min-h-14 flex-row items-center justify-between">
            <Text className="font-sans-semibold text-lg text-foreground">
              Add context
            </Text>
            <Pressable
              accessibilityRole="button"
              accessibilityLabel="Close attach menu"
              onPress={() => setAttachSheetOpen(false)}
              className="h-11 w-11 items-center justify-center active:opacity-60"
            >
              <X size={19} color={themeColors.foreground} />
            </Pressable>
          </View>

          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Browse workspace files and folders"
            onPress={() => {
              setAttachSheetOpen(false);
              onOpenFilePicker();
            }}
            className="min-h-16 flex-row items-center gap-3.5 border-b border-border py-3 active:opacity-65"
          >
            <View className="h-10 w-10 items-center justify-center rounded-xl bg-secondary">
              <FolderSearch size={19} color={themeColors.primary} />
            </View>
            <View className="flex-1 gap-0.5">
              <Text className="font-sans-medium text-[15px] text-foreground">
                Workspace files & folders
              </Text>
              <Text className="font-sans text-[13px] text-muted-foreground">
                Search or browse the session repository
              </Text>
            </View>
          </Pressable>

          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Choose image from photo library"
            disabled={!imageSupported || maxImagesReached}
            onPress={() => {
              setAttachSheetOpen(false);
              onPickPhotos();
            }}
            className={`min-h-16 flex-row items-center gap-3.5 border-b border-border py-3 active:opacity-65 ${
              !imageSupported || maxImagesReached ? "opacity-45" : ""
            }`}
          >
            <View className="h-10 w-10 items-center justify-center rounded-xl bg-secondary">
              <ImageIcon size={19} color={themeColors.foreground} />
            </View>
            <View className="flex-1 gap-0.5">
              <Text className="font-sans-medium text-[15px] text-foreground">
                Photo library
              </Text>
              <Text className="font-sans text-[13px] text-muted-foreground">
                {!imageSupported
                  ? "This harness did not advertise image support"
                  : maxImagesReached
                    ? "Maximum of 4 images attached"
                    : "Attach screenshots or photos (up to 4)"}
              </Text>
            </View>
          </Pressable>

          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Take photo with camera"
            disabled={!imageSupported || maxImagesReached}
            onPress={() => {
              setAttachSheetOpen(false);
              onTakePhoto();
            }}
            className={`min-h-16 flex-row items-center gap-3.5 py-3 active:opacity-65 ${
              !imageSupported || maxImagesReached ? "opacity-45" : ""
            }`}
          >
            <View className="h-10 w-10 items-center justify-center rounded-xl bg-secondary">
              <Camera size={19} color={themeColors.foreground} />
            </View>
            <View className="flex-1 gap-0.5">
              <Text className="font-sans-medium text-[15px] text-foreground">
                Take photo
              </Text>
              <Text className="font-sans text-[13px] text-muted-foreground">
                {!imageSupported
                  ? "This harness did not advertise image support"
                  : maxImagesReached
                    ? "Maximum of 4 images attached"
                    : "Capture a photo directly with your camera"}
              </Text>
            </View>
          </Pressable>
        </BottomSheet>
      ) : null}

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
