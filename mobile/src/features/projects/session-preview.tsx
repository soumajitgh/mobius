import { Star } from "lucide-react-native";
import { ActivityIndicator, Pressable } from "react-native";
import { useOpenSession } from "./session-navigation";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { themeColors } from "@/core/theme/tokens";
import { sessionState, StatusDot, PullRequestMark } from "./status";
import { useSessionPreview, type Project } from "./use-projects";

export function SessionPreview({
  project,
  onOpen,
}: {
  project: Project;
  onOpen: () => void;
}) {
  const open = useOpenSession();
  const query = useSessionPreview(project.id);
  const sessions = query.data?.sessions ?? [];
  return (
    <VStack className="ml-2.5 border-l border-input pl-[21px] mb-1">
      {query.isPending ? (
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
              onPress={() => open(s.project_id, s.id)}
              accessibilityRole="link"
              accessibilityHint="Open in dashboard"
              key={s.id}
              accessible
              accessibilityLabel={`${title}, ${state.label}`}
              className="min-h-11 flex-row items-center gap-2 border-t border-border active:opacity-60 py-1.5"
            >
              <Text numberOfLines={1} className="min-w-0 flex-1 text-sm">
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
              {state.filled ? (
                <StatusDot size={7} color={state.color} pulse={state.pulse} />
              ) : null}
            </Pressable>
          );
        })
      )}
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={`See all sessions in ${project.name}`}
        onPress={onOpen}
        className="min-h-11 justify-center border-t border-border active:opacity-60"
      >
        <Text className="font-sans-medium text-sm text-muted-foreground">
          See all sessions
        </Text>
      </Pressable>
    </VStack>
  );
}
