import * as Haptics from "expo-haptics";
import * as Linking from "expo-linking";
import {
  ArrowUpRight,
  ChevronLeft,
  EllipsisVertical,
  CircleCheck,
  Circle,
  Star,
} from "lucide-react-native";
import { Pressable, View } from "react-native";

import { sessionClock } from "../lib/session-list";
import { IconButton } from "@/shared/components/icon-button";
import { HStack } from "@/shared/ui/hstack";
import { Skeleton } from "@/shared/ui/skeleton";
import { Text } from "@/shared/ui/text";
import { VStack } from "@/shared/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

import { repositoryName, repositoryWebUrl, spokenTime } from "../lib/format";
import { ProjectIdentity } from "./project-identity";
import {
  PullRequestMark,
  sessionState,
  StatusDot,
} from "@/shared/components/status";
import { type Project, type ProjectSession } from "../hooks/use-projects";

export function TopBar({
  onBack,
  project,
  loading,
  onToggleStar,
  hapticsEnabled = false,
}: {
  onBack: () => void;
  project?: Project;
  loading?: boolean;
  onToggleStar?: () => void;
  hapticsEnabled?: boolean;
}) {
  const webUrl = project ? repositoryWebUrl(project.repository_url) : null;
  return (
    <HStack className="min-h-14 items-center gap-2 border-b border-border pl-2 pr-4 py-2">
      <IconButton
        variant="ghost"
        icon={ChevronLeft}
        label="Back to projects"
        onPress={onBack}
      />
      {project ? (
        <ProjectIdentity
          project={project}
          repo={repositoryName(project.repository_url)}
          detail
        />
      ) : loading ? (
        <VStack className="flex-1 gap-1.5">
          <Skeleton className="h-4 w-1/2 rounded bg-secondary" />
          <Skeleton className="h-3 w-2/3 rounded bg-secondary" />
        </VStack>
      ) : (
        <Text className="flex-1 font-sans-semibold text-base">Projects</Text>
      )}
      {webUrl ? (
        <IconButton
          icon={ArrowUpRight}
          role="link"
          label="Open repository in browser"
          onPress={() => {
            if (hapticsEnabled) {
              void Haptics.selectionAsync().catch(() => undefined);
            }
            void Linking.openURL(webUrl);
          }}
        />
      ) : null}
      {project && onToggleStar ? (
        <IconButton
          icon={Star}
          label={project.starred ? "Unstar project" : "Star project"}
          active={project.starred}
          activeColor={themeColors.statusQueued}
          onPress={onToggleStar}
        />
      ) : null}
    </HStack>
  );
}

/* ─── Session row ──────────────────────────────────────────────────────── */

export function SessionRow({
  session,
  offline,
  time,
  selecting,
  selected,
  disabled,
  onOpen,
  onSelect,
  onMenu,
}: {
  selecting: boolean;
  selected: boolean;
  disabled: boolean;
  onOpen: () => void;
  onSelect: () => void;
  onMenu: () => void;
  session: ProjectSession;
  offline: boolean;
  time: string;
}) {
  const state = sessionState(session);
  const failed = session.lifecycle === "failed";
  const title = session.title.trim();

  const label = [
    title || "Untitled session",
    session.project_name,
    state.label,
    session.starred ? "starred" : null,
    session.pull_request
      ? `pull request ${session.pull_request.number}, ${session.pull_request.state}`
      : null,
    failed && session.last_error ? session.last_error : null,
    spokenTime(time),
  ]
    .filter(Boolean)
    .join(", ");

  return (
    <HStack className="items-center">
      <Pressable
        accessibilityRole={selecting ? "checkbox" : "link"}
        accessibilityHint={
          selecting || offline
            ? undefined
            : "Open session. Long press to select."
        }
        accessibilityState={selecting ? { checked: selected } : undefined}
        accessibilityLabel={label}
        disabled={disabled}
        onPress={selecting ? onSelect : onOpen}
        onLongPress={offline ? undefined : onSelect}
        className="min-h-16 flex-1 flex-row items-center gap-3 py-2.5 active:opacity-60"
      >
        {selecting &&
          (selected ? (
            <CircleCheck size={18} color={themeColors.primary} />
          ) : (
            <Circle size={18} color={themeColors.mutedForeground} />
          ))}
        <View className="min-w-0 flex-1 gap-1">
          <HStack className="items-center gap-1.5">
            <Text
              numberOfLines={1}
              className={`shrink font-sans-medium text-[15px] leading-5 ${title ? "text-foreground" : "text-muted-foreground"}`}
            >
              {title || "Untitled session"}
            </Text>
            {session.starred && (
              <Star
                size={12}
                color={themeColors.statusQueued}
                fill={themeColors.statusQueued}
              />
            )}
          </HStack>
          <HStack className="items-center gap-2">
            <Text
              numberOfLines={1}
              className="shrink font-sans text-[13px] leading-4 text-muted-foreground"
            >
              {session.project_name?.trim() ||
                session.branch ||
                "Unknown project"}
            </Text>
            {state.filled && (
              <HStack className="items-center gap-1.5">
                <StatusDot
                  size={6}
                  color={state.color}
                  filled
                  pulse={state.pulse && !offline}
                />
                <Text
                  className="font-sans-medium text-xs"
                  style={{ color: state.color }}
                >
                  {state.label}
                </Text>
              </HStack>
            )}
            {session.pull_request && (
              <PullRequestMark pr={session.pull_request} />
            )}
          </HStack>
          {failed && session.last_error ? (
            <Text numberOfLines={2} className="text-xs text-destructive">
              {session.last_error}
            </Text>
          ) : null}
        </View>
        <Text
          numberOfLines={1}
          className="font-sans text-xs text-muted-foreground"
          style={{ fontVariant: ["tabular-nums"] }}
        >
          {sessionClock(time)}
        </Text>
      </Pressable>
      {!selecting && !offline && (
        <Pressable
          disabled={disabled}
          accessibilityRole="button"
          accessibilityLabel={`Actions for ${title || "Untitled session"}`}
          onPress={onMenu}
          className="-mr-2 h-11 w-11 items-center justify-center active:opacity-60"
        >
          <EllipsisVertical size={17} color={themeColors.mutedForeground} />
        </Pressable>
      )}
    </HStack>
  );
}
