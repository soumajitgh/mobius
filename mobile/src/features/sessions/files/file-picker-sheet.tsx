import * as Haptics from "expo-haptics";
import {
  Check,
  ChevronDown,
  ChevronRight,
  FileCode2,
  FileText,
  Folder,
  FolderOpen,
  Sparkles,
  X,
} from "lucide-react-native";
import { useCallback, useMemo, useState } from "react";
import {
  ActivityIndicator,
  FlatList,
  Modal,
  Pressable,
  View,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { ListNotice } from "@/shared/components/list-layout";
import { SearchField } from "@/shared/components/search-field";
import {
  SegmentedControl,
  type SegmentOption,
} from "@/shared/components/segmented-control";
import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { EmptyState } from "@/shared/components/list-parts";

import {
  buildFileTree,
  buildSuggestedFiles,
  flattenVisibleTree,
  searchWorkspaceEntries,
  type ChangedFileSignal,
  type FlattenedTreeRow,
  type SearchResultEntry,
  type SuggestedFile,
  type TranscriptToolSignal,
  type WorkspaceFileEntry,
  type WorkspaceReference,
} from "./file-tree-model";

type PickerTab = "suggested" | "explorer";

const CODE_EXTENSIONS = new Set([
  "ts",
  "tsx",
  "js",
  "jsx",
  "mjs",
  "cjs",
  "go",
  "py",
  "rs",
  "java",
  "kt",
  "swift",
  "c",
  "cpp",
  "h",
  "hpp",
  "rb",
  "php",
  "sh",
  "sql",
  "yaml",
  "yml",
  "json",
  "toml",
  "css",
  "scss",
  "html",
  "templ",
]);

function isCodeFile(name: string): boolean {
  const dot = name.lastIndexOf(".");
  if (dot < 0) return false;
  return CODE_EXTENSIONS.has(name.slice(dot + 1).toLowerCase());
}

function gitStatusBadge(status?: WorkspaceFileEntry["git_status"]) {
  switch (status) {
    case "added":
      return { letter: "A", color: themeColors.statusReady };
    case "untracked":
      return { letter: "U", color: themeColors.statusReady };
    case "renamed":
      return { letter: "R", color: themeColors.statusBuilding };
    case "deleted":
      return { letter: "D", color: themeColors.destructive };
    case "modified":
      return { letter: "M", color: themeColors.statusQueued };
    default:
      return null;
  }
}

function refKey(ref: WorkspaceReference): string {
  return `${ref.kind}:${ref.path}`;
}

function SelectionBox({
  selected,
  label,
  onPress,
}: {
  selected: boolean;
  label: string;
  onPress: () => void;
}) {
  return (
    <Pressable
      accessibilityRole="checkbox"
      accessibilityLabel={label}
      accessibilityState={{ checked: selected }}
      hitSlop={6}
      onPress={onPress}
      className="h-11 w-11 items-center justify-center active:opacity-70"
    >
      <View
        className={`h-6 w-6 items-center justify-center rounded-md border ${
          selected
            ? "border-primary bg-primary"
            : "border-muted-foreground/50 bg-transparent"
        }`}
      >
        {selected ? (
          <Check
            size={14}
            strokeWidth={2.8}
            color={themeColors.primaryForeground}
          />
        ) : null}
      </View>
    </Pressable>
  );
}

type FilePickerSheetProps = {
  isOpen: boolean;
  onClose: () => void;
  files: readonly WorkspaceFileEntry[];
  truncated?: boolean;
  isPending: boolean;
  error: unknown;
  onRetry: () => void;
  transcriptTools: readonly TranscriptToolSignal[];
  changedFiles: readonly ChangedFileSignal[];
  selected: readonly WorkspaceReference[];
  maxSelections?: number;
  hapticsEnabled: boolean;
  onConfirm: (next: WorkspaceReference[]) => void;
};

export function FilePickerSheet(props: FilePickerSheetProps) {
  if (!props.isOpen) return null;
  return <FilePickerSheetBody {...props} />;
}

function FilePickerSheetBody({
  onClose,
  files,
  truncated,
  isPending,
  error,
  onRetry,
  transcriptTools,
  changedFiles,
  selected,
  maxSelections = 20,
  hapticsEnabled,
  onConfirm,
}: FilePickerSheetProps) {
  const [query, setQuery] = useState("");
  const [tabOverride, setTabOverride] = useState<PickerTab | null>(null);
  const [draft, setDraft] = useState<WorkspaceReference[]>(() => [...selected]);
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());

  const { roots, folderPaths } = useMemo(() => buildFileTree(files), [files]);

  const suggested = useMemo(
    () => buildSuggestedFiles(files, transcriptTools, changedFiles, 30),
    [files, transcriptTools, changedFiles],
  );

  const tab: PickerTab =
    tabOverride ??
    (!isPending && suggested.length === 0 && files.length > 0
      ? "explorer"
      : "suggested");

  const visibleRows = useMemo(
    () => flattenVisibleTree(roots, expanded),
    [roots, expanded],
  );

  const searchResults = useMemo(
    () => searchWorkspaceEntries(files, folderPaths, query, 80),
    [files, folderPaths, query],
  );

  const selectedKeys = useMemo(() => new Set(draft.map(refKey)), [draft]);

  const toggleRef = useCallback(
    (ref: WorkspaceReference) => {
      const key = refKey(ref);
      setDraft((prev) => {
        if (prev.some((r) => refKey(r) === key)) {
          return prev.filter((r) => refKey(r) !== key);
        }
        if (prev.length >= maxSelections) {
          return prev;
        }
        return [...prev, ref];
      });
      if (hapticsEnabled) {
        void Haptics.selectionAsync().catch(() => undefined);
      }
    },
    [hapticsEnabled, maxSelections],
  );

  const toggleFolder = useCallback((path: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(path)) {
        next.delete(path);
      } else {
        next.add(path);
      }
      return next;
    });
  }, []);

  const tabOptions = useMemo<readonly SegmentOption<PickerTab>[]>(
    () => [
      {
        id: "suggested",
        label: "Suggested",
        count: suggested.length || undefined,
      },
      {
        id: "explorer",
        label: "Explorer",
        count: files.length || undefined,
      },
    ],
    [suggested.length, files.length],
  );

  const searching = query.trim().length > 0;

  const renderSuggestedItem = useCallback(
    ({ item }: { item: SuggestedFile }) => {
      const ref: WorkspaceReference = { path: item.path, kind: "file" };
      const isSelected = selectedKeys.has(refKey(ref));
      const badge = gitStatusBadge(item.gitStatus);
      const FileGlyph = isCodeFile(item.name) ? FileCode2 : FileText;
      return (
        <Pressable
          accessibilityRole="checkbox"
          accessibilityState={{ checked: isSelected }}
          accessibilityLabel={`${item.path}, ${item.reason}`}
          onPress={() => toggleRef(ref)}
          className={`min-h-16 flex-row items-center gap-3 border-b border-border px-4 py-2.5 active:opacity-70 ${
            isSelected ? "bg-primary/10" : ""
          }`}
        >
          <FileGlyph size={18} color={themeColors.mutedForeground} />
          <View className="min-w-0 flex-1 gap-0.5">
            <HStack className="items-center gap-2">
              <Text
                numberOfLines={1}
                className="shrink font-mono-medium text-[14px] leading-5 text-foreground"
              >
                {item.name}
              </Text>
              <View className="rounded-md bg-secondary px-1.5 py-0.5">
                <Text className="font-sans-medium text-[11px] text-muted-foreground">
                  {item.reason}
                </Text>
              </View>
            </HStack>
            {item.dir ? (
              <Text
                numberOfLines={1}
                ellipsizeMode="middle"
                className="font-mono text-[12px] leading-4 text-muted-foreground"
              >
                {item.dir}
              </Text>
            ) : null}
          </View>
          {badge ? (
            <Text
              className="font-mono-semibold text-[12px]"
              style={{ color: badge.color }}
            >
              {badge.letter}
            </Text>
          ) : null}
          <SelectionBox
            selected={isSelected}
            label={`Select ${item.path}`}
            onPress={() => toggleRef(ref)}
          />
        </Pressable>
      );
    },
    [selectedKeys, toggleRef],
  );

  const renderTreeRow = useCallback(
    ({ item }: { item: FlattenedTreeRow }) => {
      const isFolder = item.kind === "folder";
      const ref: WorkspaceReference = {
        path: item.path,
        kind: isFolder ? "directory" : "file",
      };
      const isSelected = selectedKeys.has(refKey(ref));
      const badge = gitStatusBadge(item.gitStatus);
      const indent = Math.min(item.depth, 6) * 16;
      const FileGlyph = isCodeFile(item.displayName) ? FileCode2 : FileText;

      return (
        <View
          className={`min-h-12 flex-row items-center border-b border-border/50 pr-2 ${
            isSelected ? "bg-primary/10" : ""
          }`}
          style={{ paddingLeft: 12 + indent }}
        >
          <Pressable
            accessibilityRole="button"
            accessibilityLabel={
              isFolder
                ? `${item.expanded ? "Collapse" : "Expand"} folder ${item.path}`
                : `Select file ${item.path}`
            }
            accessibilityState={
              isFolder ? { expanded: item.expanded } : { checked: isSelected }
            }
            onPress={() =>
              isFolder ? toggleFolder(item.path) : toggleRef(ref)
            }
            className="min-h-12 flex-1 flex-row items-center gap-2 py-2 active:opacity-65"
          >
            {isFolder ? (
              <>
                {item.expanded ? (
                  <ChevronDown size={15} color={themeColors.mutedForeground} />
                ) : (
                  <ChevronRight size={15} color={themeColors.mutedForeground} />
                )}
                {item.expanded ? (
                  <FolderOpen size={17} color={themeColors.statusQueued} />
                ) : (
                  <Folder size={17} color={themeColors.statusQueued} />
                )}
              </>
            ) : (
              <>
                <View className="w-[15px]" />
                <FileGlyph size={16} color={themeColors.mutedForeground} />
              </>
            )}
            <Text
              numberOfLines={1}
              ellipsizeMode="middle"
              className={`flex-1 font-mono text-[13px] leading-5 ${
                isFolder
                  ? "font-mono-medium text-foreground"
                  : "text-foreground/90"
              }`}
            >
              {item.displayName}
            </Text>
            {isFolder && item.hasChanges ? (
              <View
                className="h-2 w-2 rounded-full"
                style={{ backgroundColor: themeColors.statusQueued }}
              />
            ) : badge ? (
              <Text
                className="pr-1 font-mono-semibold text-[12px]"
                style={{ color: badge.color }}
              >
                {badge.letter}
              </Text>
            ) : null}
          </Pressable>
          <SelectionBox
            selected={isSelected}
            label={`Select ${isFolder ? "folder" : "file"} ${item.path}`}
            onPress={() => toggleRef(ref)}
          />
        </View>
      );
    },
    [selectedKeys, toggleFolder, toggleRef],
  );

  const renderSearchItem = useCallback(
    ({ item }: { item: SearchResultEntry }) => {
      const ref: WorkspaceReference = { path: item.path, kind: item.kind };
      const isSelected = selectedKeys.has(refKey(ref));
      const isFolder = item.kind === "directory";
      const badge = gitStatusBadge(item.gitStatus);
      const FileGlyph = isCodeFile(item.name) ? FileCode2 : FileText;

      return (
        <Pressable
          accessibilityRole="checkbox"
          accessibilityState={{ checked: isSelected }}
          accessibilityLabel={`${isFolder ? "Folder" : "File"} ${item.path}`}
          onPress={() => toggleRef(ref)}
          className={`min-h-14 flex-row items-center gap-3 border-b border-border px-4 py-2 active:opacity-70 ${
            isSelected ? "bg-primary/10" : ""
          }`}
        >
          {isFolder ? (
            <Folder size={18} color={themeColors.statusQueued} />
          ) : (
            <FileGlyph size={18} color={themeColors.mutedForeground} />
          )}
          <View className="min-w-0 flex-1 gap-0.5">
            <HStack className="items-center gap-1.5">
              <Text
                numberOfLines={1}
                className="shrink font-mono-medium text-[14px] leading-5 text-foreground"
              >
                {item.name}
                {isFolder ? "/" : ""}
              </Text>
              {isFolder ? (
                <View className="rounded bg-secondary px-1.5 py-0.5">
                  <Text className="font-sans text-[11px] text-muted-foreground">
                    Folder
                  </Text>
                </View>
              ) : null}
            </HStack>
            {item.dir ? (
              <Text
                numberOfLines={1}
                ellipsizeMode="middle"
                className="font-mono text-[12px] leading-4 text-muted-foreground"
              >
                {item.dir}
              </Text>
            ) : null}
          </View>
          {badge ? (
            <Text
              className="font-mono-semibold text-[12px]"
              style={{ color: badge.color }}
            >
              {badge.letter}
            </Text>
          ) : null}
          <SelectionBox
            selected={isSelected}
            label={`Select ${item.path}`}
            onPress={() => toggleRef(ref)}
          />
        </Pressable>
      );
    },
    [selectedKeys, toggleRef],
  );

  return (
    <Modal
      animationType="slide"
      presentationStyle="pageSheet"
      onRequestClose={onClose}
    >
      <SafeAreaView
        edges={["top", "left", "right", "bottom"]}
        className="flex-1 bg-background"
      >
        <View className="min-h-14 flex-row items-center justify-between border-b border-border px-4">
          <View className="flex-1">
            <Text className="font-sans-semibold text-[18px] text-foreground">
              Attach workspace files
            </Text>
            <Text className="font-sans text-[12px] text-muted-foreground">
              Select files or folders to reference in your prompt
            </Text>
          </View>
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Close file picker"
            onPress={onClose}
            className="h-11 w-11 items-center justify-center active:opacity-60"
          >
            <X size={20} color={themeColors.foreground} />
          </Pressable>
        </View>

        <View className="px-4 py-2.5">
          <SearchField
            value={query}
            onChangeText={setQuery}
            placeholder="Search files and folders…"
          />
        </View>

        {!searching ? (
          <SegmentedControl
            options={tabOptions}
            value={tab}
            onChange={setTabOverride}
            hapticsEnabled={hapticsEnabled}
          />
        ) : null}

        {truncated ? (
          <Text className="border-b border-border px-4 py-1.5 font-sans text-[12px] text-status-queued">
            Showing the first {files.length.toLocaleString()} workspace files.
          </Text>
        ) : null}

        {isPending && files.length === 0 ? (
          <View className="flex-1 items-center justify-center gap-2">
            <ActivityIndicator color={themeColors.primary} />
            <Text className="font-sans text-[13px] text-muted-foreground">
              Loading workspace files…
            </Text>
          </View>
        ) : error && files.length === 0 ? (
          <View className="flex-1 justify-center px-6">
            <EmptyState
              icon={Folder}
              title="Couldn't list workspace files"
              message="Make sure the session sandbox is running and try again."
              action={{ label: "Retry", onPress: onRetry }}
            />
          </View>
        ) : searching ? (
          <FlatList
            data={searchResults}
            keyExtractor={(item) => `${item.kind}:${item.path}`}
            renderItem={renderSearchItem}
            keyboardShouldPersistTaps="handled"
            keyboardDismissMode="on-drag"
            ListEmptyComponent={
              <ListNotice
                title="No matching files or folders"
                message={`Nothing in the workspace matches “${query.trim()}”.`}
                action={{ label: "Clear search", onPress: () => setQuery("") }}
              />
            }
          />
        ) : tab === "suggested" ? (
          <FlatList
            data={suggested}
            keyExtractor={(item) => item.path}
            renderItem={renderSuggestedItem}
            keyboardShouldPersistTaps="handled"
            ListEmptyComponent={
              <View className="py-12">
                <EmptyState
                  icon={Sparkles}
                  title="No recently edited files yet"
                  message="Files touched by the agent, modified in Git, or edited recently will appear here."
                  action={{
                    label: "Browse Explorer",
                    onPress: () => setTabOverride("explorer"),
                  }}
                />
              </View>
            }
          />
        ) : (
          <FlatList
            data={visibleRows}
            keyExtractor={(item) => `${item.kind}:${item.path}`}
            renderItem={renderTreeRow}
            keyboardShouldPersistTaps="handled"
            ListEmptyComponent={
              <View className="py-12">
                <EmptyState
                  icon={Folder}
                  title="Workspace is empty"
                  message="No tracked or untracked files were found in this session."
                />
              </View>
            }
          />
        )}

        <View className="border-t border-border bg-card px-4 py-3">
          <HStack className="items-center justify-between gap-3">
            <View className="flex-1">
              <Text className="font-sans-medium text-[14px] text-foreground">
                {draft.length === 0
                  ? "No items selected"
                  : `${draft.length} ${draft.length === 1 ? "item" : "items"} selected`}
              </Text>
              {draft.length >= maxSelections ? (
                <Text className="font-sans text-[12px] text-status-queued">
                  Maximum of {maxSelections} references per message
                </Text>
              ) : null}
            </View>
            {draft.length > 0 ? (
              <Pressable
                accessibilityRole="button"
                onPress={() => setDraft([])}
                className="min-h-11 justify-center rounded-xl px-3 active:opacity-60"
              >
                <Text className="font-sans-medium text-[14px] text-muted-foreground">
                  Clear
                </Text>
              </Pressable>
            ) : null}
            <Pressable
              accessibilityRole="button"
              onPress={() => {
                if (hapticsEnabled) {
                  void Haptics.impactAsync(
                    Haptics.ImpactFeedbackStyle.Light,
                  ).catch(() => undefined);
                }
                onConfirm(draft);
                onClose();
              }}
              className="min-h-11 justify-center rounded-xl bg-primary px-5 active:opacity-80"
            >
              <Text className="font-sans-semibold text-[14px] text-primary-foreground">
                {draft.length > 0 ? `Attach (${draft.length})` : "Done"}
              </Text>
            </Pressable>
          </HStack>
        </View>
      </SafeAreaView>
    </Modal>
  );
}
