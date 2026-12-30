import { Star } from "lucide-react-native";
import { ActivityIndicator, Pressable } from "react-native";
import { relativeTime } from "../lib/format";
import { useOpenSession } from "./session-navigation";
import { Text } from "@/shared/ui/text";
import { VStack } from "@/shared/ui/vstack";
import { themeColors } from "@/core/theme/tokens";
import {
  sessionState,
  StatusDot,
  PullRequestMark,
} from "@/shared/components/status";
import { useSessionPreview, type Project } from "../hooks/use-projects";

export function SessionPreview({
  project,
  offline,
  onOpen,
}: {
  offline: boolean;
  project: Project;
  onOpen: () => void;
}) {
  const open = useOpenSession();
  const query = useSessionPreview(project.id);
  const sessions = query.data?.sessions ?? [];
  return (
    <VStack className="ml-1 border-l border-input pl-4 mb-2">
      {(offline || query.isPaused) && !sessions.length ? (
        <Text className="py-3 text-sm text-muted-foreground">
          Reconnect to load sessions.
        </Text>
      ) : query.isPending ? (
        <ActivityIndicator
          className="my-3"
          color={themeColors.mutedForeground}
        />
      ) : query.isError && !sessions.length ? (
        <Pressable
          accessibilityRole="button"
          onPress={() => void query.refetch()}
          className="min-h-11 justify-center"
        >
          <Text className="text-sm text-muted-foreground">
            Couldn’t load sessions. Tap to retry.
          </Text>
        </Pressable>
      ) : !sessions.length ? (
        <Text className="py-2 text-sm text-muted-foreground">
          No sessions yet
        </Text>
      ) : (
        sessions.map((s) => {
          const state = sessionState(s);
          const title = s.title.trim() || "Untitled session";
          return (
            <Pressable
              disabled={offline}
              onPress={() => open(s.project_id, s.id)}
              accessibilityRole="link"
              accessibilityHint="Open session"
              key={s.id}
              accessible
              accessibilityLabel={`${title}, ${state.label}`}
              className="min-h-11 flex-row items-center gap-2 active:opacity-60 py-1.5"
            >
              <Text numberOfLines={1} className="min-w-0 shrink text-sm">
                {title}
              </Text>
              {s.starred ? (
                <Star
                  size={11}
                  color={themeColors.statusQueued}
                  fill={themeColors.statusQueued}
                />
              ) : null}
              {s.pull_request ? <PullRequestMark pr={s.pull_request} /> : null}
              <VStack className="grow" />
              <Text className="min-w-12 text-right text-xs text-muted-foreground">
                {relativeTime(s.updated_at)}
              </Text>
              {state.filled ? (
                <StatusDot
                  size={6}
                  filled
                  color={state.color}
                  pulse={!offline && state.pulse}
                />
              ) : null}
            </Pressable>
          );
        })
      )}
      {!offline && query.isError && sessions.length > 0 && (
        <Pressable
          accessibilityRole="button"
          className="min-h-11 justify-center"
          onPress={() => void query.refetch()}
        >
          <Text className="text-xs text-muted-foreground">
            Couldn’t refresh. Tap to retry.
          </Text>
        </Pressable>
      )}
      {!offline && (
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`See all sessions in ${project.name}`}
          onPress={onOpen}
          className="min-h-11 justify-center active:opacity-60"
        >
          <Text className="font-sans-medium text-[13px] text-primary">
            See all sessions
          </Text>
        </Pressable>
      )}
    </VStack>
  );
}
