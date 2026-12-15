import * as Haptics from "expo-haptics";
import {
  AlertCircle,
  ArrowUp,
  Camera,
  ChevronDown,
  FileCode2,
  Folder,
  FolderSearch,
  Image as ImageIcon,
  Plus,
  Shield,
  ShieldCheck,
  Square,
  SquareSlash,
  X,
  type LucideIcon,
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

import { ModelPicker } from "./model-picker";
import { useLLMProfiles } from "./use-session";
import type { RankedCommand } from "./command-ranking";
import type { WorkspaceReference } from "./file-tree-model";
import type { Session, SessionAttachment, SessionCommand } from "./transcript";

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

const MAX_IMAGES = 4;

/** Drops a provider prefix such as `meta/` so the model name fits the toolbar. */
function shortModelLabel(label: string): string {
  const tail = label.split("/").pop();
  return tail || label;
}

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
  commandSuggestions,
  commandsLoading,
  commandsFailed,
  reviewing,
  busy,
  sending,
  cancelling,
  hapticsEnabled,
  onOpenFilePicker,
  onOpenCommands,
  onSelectCommand,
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
  /** Ranked matches while the draft is a bare `/query`; null otherwise. */
  commandSuggestions: readonly RankedCommand[] | null;
  commandsLoading: boolean;
  commandsFailed: boolean;
  reviewing: boolean;
  busy: boolean;
  sending: boolean;
  cancelling: boolean;
  hapticsEnabled: boolean;
  onOpenFilePicker: () => void;
  onOpenCommands: () => void;
  onSelectCommand: (command: SessionCommand) => void;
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
  const [addSheetOpen, setAddSheetOpen] = useState(false);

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
  const models = useLLMProfiles();
  const profiles = models.data?.profiles ?? [];
  const selectedModel = profiles.find(
    (p) =>
      p.id === session.profile_id && p.harnesses.includes(session.harness_kind),
  );
  const missingModel =
    !session.profile_id || (Boolean(models.data) && !selectedModel);
  const profileLabel =
    selectedModel?.model ?? (missingModel ? "Select model" : "Model");
  const canSend =
    !missingModel &&
    ready &&
    !busy &&
    !sending &&
    !uploadingAny &&
    !failedAny &&
    hasPayload;

  const imageSupported =
    session.prompt_capabilities === undefined
      ? true
      : session.prompt_capabilities.image;
  const maxImagesReached = images.length >= MAX_IMAGES;
  const imagesDisabled = !imageSupported || maxImagesReached;

  const activeCommandHint = useMemo(() => {
    if (!text.startsWith("/")) return null;
    const match = /^\/([^\s]+)(?:\s|$)/.exec(text);
    if (!match) return null;
    const cmdName = match[1].toLowerCase();
    const cmd = commands.find((c) => c.name.toLowerCase() === cmdName);
    if (!cmd?.input_hint) return null;
    return { name: cmd.name, hint: cmd.input_hint };
  }, [text, commands]);

  const approvalOptions =
    session.harness_kind === "codex"
      ? APPROVAL_OPTIONS.filter((o) => o.id === "auto")
      : APPROVAL_OPTIONS;

  const tick = () => {
    if (hapticsEnabled) void Haptics.selectionAsync().catch(() => undefined);
  };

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
  const showCommandSuggestions =
    focused && ready && commandSuggestions !== null;

  return (
    <View
      className="rounded-t-3xl border-t bg-card px-2 pb-1 pt-2"
      style={{ borderColor: focused ? themeColors.input : themeColors.border }}
    >
      {missingModel && (
        <Text
          accessibilityLiveRegion="polite"
          className="px-2.5 pt-1 text-[13px] text-primary"
        >
          Choose another model to continue.
        </Text>
      )}
      {showCommandSuggestions ? (
        <CommandSuggestions
          query={text.slice(1)}
          suggestions={commandSuggestions}
          loading={commandsLoading}
          failed={commandsFailed}
          available={commands.length > 0}
          onSelect={(command) => {
            tick();
            onSelectCommand(command);
          }}
        />
      ) : null}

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
        accessibilityHint="Type / to run a command"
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
          paddingHorizontal: 10,
          paddingVertical: 10,
          minHeight: 44,
          maxHeight: 130,
          fontSize: 16,
          lineHeight: 22,
          fontFamily: "Geist_400Regular",
        }}
      />

      <HStack className="mt-3 items-center gap-1">
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={
            totalAttachments > 0
              ? `Add files, images or commands (${totalAttachments} attached)`
              : "Add files, images or commands"
          }
          disabled={!ready || sending}
          onPress={() => {
            Keyboard.dismiss();
            tick();
            setAddSheetOpen(true);
          }}
          className={`relative h-11 w-11 items-center justify-center active:opacity-60 ${
            !ready || sending ? "opacity-40" : ""
          }`}
        >
          <View className="h-8 w-8 items-center justify-center rounded-full bg-secondary">
            <Plus size={18} color={themeColors.foreground} />
          </View>
          {totalAttachments > 0 ? (
            <View className="absolute right-0 top-0.5 min-w-[16px] items-center justify-center rounded-full bg-primary px-1">
              <Text className="font-mono-semibold text-[10px] text-primary-foreground">
                {totalAttachments}
              </Text>
            </View>
          ) : null}
        </Pressable>

        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`Model: ${profileLabel}`}
          disabled={busy}
          onPress={() => {
            Keyboard.dismiss();
            setProfileSheetOpen(true);
            if (models.isStale) void models.refetch();
          }}
          className={`min-h-11 shrink flex-row items-center gap-1 px-1.5 active:opacity-60 ${
            busy ? "opacity-50" : ""
          }`}
        >
          <Text
            numberOfLines={1}
            ellipsizeMode="tail"
            className="shrink font-sans-medium text-[13px] text-muted-foreground"
          >
            {shortModelLabel(profileLabel)}
          </Text>
          <ChevronDown size={13} color={themeColors.mutedForeground} />
        </Pressable>

        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`Tool approval: ${session.approval}`}
          disabled={busy}
          onPress={() => setApprovalSheetOpen(true)}
          className={`min-h-11 flex-row items-center gap-1 px-1.5 active:opacity-60 ${
            busy ? "opacity-50" : ""
          }`}
        >
          {session.approval === "ask" ? (
            <Shield size={14} color={themeColors.statusQueued} />
          ) : (
            <ShieldCheck size={14} color={themeColors.statusReady} />
          )}
          <Text className="font-sans-medium text-[13px] text-muted-foreground">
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
            className={`h-9 w-9 items-center justify-center rounded-full ${canSend || busy ? "bg-primary" : "bg-secondary"}`}
          >
            {(busy ? cancelling : sending || uploadingAny) ? (
              <ActivityIndicator size="small" color={themeColors.foreground} />
            ) : busy ? (
              <Square
                size={13}
                fill={themeColors.primaryForeground}
                color={themeColors.primaryForeground}
              />
            ) : (
              <ArrowUp
                size={19}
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

      {addSheetOpen ? (
        <BottomSheet close={() => setAddSheetOpen(false)}>
          <View className="min-h-14 flex-row items-center justify-between">
            <Text className="font-sans-semibold text-lg text-foreground">
              Add to message
            </Text>
            <Pressable
              accessibilityRole="button"
              accessibilityLabel="Close"
              onPress={() => setAddSheetOpen(false)}
              className="h-11 w-11 items-center justify-center active:opacity-60"
            >
              <X size={19} color={themeColors.foreground} />
            </Pressable>
          </View>

          <HStack className="gap-2 pb-3">
            <AddTile
              icon={FolderSearch}
              label="Files"
              accessibilityLabel="Browse workspace files and folders"
              accent
              onPress={() => {
                setAddSheetOpen(false);
                onOpenFilePicker();
              }}
            />
            <AddTile
              icon={ImageIcon}
              label="Photos"
              accessibilityLabel="Choose image from photo library"
              disabled={imagesDisabled}
              onPress={() => {
                setAddSheetOpen(false);
                onPickPhotos();
              }}
            />
            <AddTile
              icon={Camera}
              label="Camera"
              accessibilityLabel="Take photo with camera"
              disabled={imagesDisabled}
              onPress={() => {
                setAddSheetOpen(false);
                onTakePhoto();
              }}
            />
            <AddTile
              icon={SquareSlash}
              label="Commands"
              accessibilityLabel="Browse slash commands"
              onPress={() => {
                setAddSheetOpen(false);
                onOpenCommands();
              }}
            />
          </HStack>

          <Text className="pb-3 font-sans text-[13px] leading-[18px] text-muted-foreground">
            {!imageSupported
              ? "This harness did not advertise image support. "
              : `${images.length} of ${MAX_IMAGES} images attached. `}
            Type / in the message to filter commands as you go.
          </Text>
        </BottomSheet>
      ) : null}

      {profileSheetOpen && (
        <ModelPicker
          profiles={profiles}
          harness={session.harness_kind}
          value={selectedModel?.id}
          loading={models.isFetching}
          failed={models.isError}
          retry={() => void models.refetch()}
          close={() => setProfileSheetOpen(false)}
          onChange={(id) => {
            if (!busy) {
              tick();
              onChangeProfile(id);
            }
          }}
        />
      )}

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

function AddTile({
  icon: Icon,
  label,
  accessibilityLabel,
  accent,
  disabled,
  onPress,
}: {
  icon: LucideIcon;
  label: string;
  accessibilityLabel: string;
  accent?: boolean;
  disabled?: boolean;
  onPress: () => void;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={accessibilityLabel}
      accessibilityState={{ disabled: Boolean(disabled) }}
      disabled={disabled}
      onPress={onPress}
      className={`min-h-20 flex-1 items-center justify-center gap-2 rounded-2xl bg-secondary px-1 py-3 active:opacity-65 ${
        disabled ? "opacity-40" : ""
      }`}
    >
      <Icon
        size={21}
        color={accent ? themeColors.primary : themeColors.foreground}
      />
      <Text
        numberOfLines={1}
        className="font-sans-medium text-[13px] text-foreground"
      >
        {label}
      </Text>
    </Pressable>
  );
}

const SUGGESTION_ROW_HEIGHT = 44;
const MAX_VISIBLE_SUGGESTIONS = 5;

function CommandSuggestions({
  query,
  suggestions,
  loading,
  failed,
  available,
  onSelect,
}: {
  query: string;
  suggestions: readonly RankedCommand[];
  loading: boolean;
  failed: boolean;
  available: boolean;
  onSelect: (command: SessionCommand) => void;
}) {
  if (suggestions.length === 0) {
    const notice = loading
      ? "Loading commands…"
      : failed && !available
        ? "Couldn't load commands. Retry from + › Commands."
        : !available
          ? "This harness has not advertised any commands yet."
          : `No command matches “/${query}”.`;
    return (
      <HStack className="min-h-11 items-center gap-2 border-b border-border px-2.5">
        {loading ? (
          <ActivityIndicator size="small" color={themeColors.mutedForeground} />
        ) : null}
        <Text className="flex-1 font-sans text-[13px] text-muted-foreground">
          {notice}
        </Text>
      </HStack>
    );
  }

  return (
    <ScrollView
      keyboardShouldPersistTaps="always"
      accessibilityLabel="Matching commands"
      className="border-b border-border"
      style={{
        maxHeight: SUGGESTION_ROW_HEIGHT * MAX_VISIBLE_SUGGESTIONS + 4,
        flexGrow: 0,
      }}
      contentContainerStyle={{ paddingVertical: 2 }}
    >
      {suggestions.map(({ command, badge }) => (
        <Pressable
          key={command.name}
          accessibilityRole="button"
          accessibilityLabel={`/${command.name}${command.description ? `, ${command.description}` : ""}`}
          onPress={() => onSelect(command)}
          className="flex-row items-center gap-2 rounded-lg px-2.5 active:bg-secondary"
          style={{ minHeight: SUGGESTION_ROW_HEIGHT }}
        >
          <Text
            numberOfLines={1}
            className="max-w-[55%] font-mono-medium text-[14px] text-foreground"
          >
            /{command.name}
          </Text>
          {command.input_hint ? (
            <Text
              numberOfLines={1}
              className="max-w-[30%] shrink font-mono text-[11px] text-muted-foreground"
            >
              {command.input_hint}
            </Text>
          ) : null}
          <Text
            numberOfLines={1}
            className="flex-1 font-sans text-[13px] text-muted-foreground"
          >
            {command.description ?? ""}
          </Text>
          {badge === "Suggested" ? (
            <Text className="font-sans-medium text-[11px] text-primary">
              Suggested
            </Text>
          ) : null}
        </Pressable>
      ))}
    </ScrollView>
  );
}
