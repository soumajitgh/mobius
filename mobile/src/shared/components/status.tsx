import {
  GitMerge,
  GitPullRequest,
  GitPullRequestClosed,
  GitPullRequestDraft,
} from "lucide-react-native";
import React, { useEffect } from "react";
import { View } from "react-native";
import Animated, {
  cancelAnimation,
  Easing,
  useAnimatedStyle,
  useReducedMotion,
  useSharedValue,
  withRepeat,
  withTiming,
} from "react-native-reanimated";

import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { seriesColors, themeColors } from "@/core/theme/tokens";

import type { components } from "@/core/api/generated";
type Session = components["schemas"]["Session"];

export type SessionState = {
  label: string;
  color: string;
  /** Filled dots mark states that need attention; idle is a ring. */
  filled: boolean;
  pulse: boolean;
};

/**
 * Maps a session to one visual state, most urgent first: a running turn
 * outranks the harness status.
 */
export function sessionState(s: Session): SessionState {
  switch (s.lifecycle) {
    case "failed":
      return {
        label: "Failed",
        color: themeColors.destructive,
        filled: true,
        pulse: false,
      };
    case "working":
      return {
        label: "Working",
        color: themeColors.statusBuilding,
        filled: true,
        pulse: true,
      };
    case "starting":
      return {
        label: "Starting",
        color: themeColors.statusQueued,
        filled: true,
        pulse: true,
      };
    default:
      return {
        label: "Idle",
        color: themeColors.mutedForeground,
        filled: false,
        pulse: false,
      };
  }
}

/**
 * 8pt status dot. Pulsing dots draw a fading halo, unless the system asks
 * for reduced motion.
 */
export function StatusDot({
  color,
  filled = true,
  pulse = false,
  size = 8,
}: {
  color: string;
  filled?: boolean;
  pulse?: boolean;
  size?: number;
}) {
  const reducedMotion = useReducedMotion();
  const progress = useSharedValue(0);
  const animate = pulse && !reducedMotion;

  useEffect(() => {
    if (!animate) {
      cancelAnimation(progress);
      progress.value = 0;
      return;
    }
    progress.value = withRepeat(
      withTiming(1, { duration: 1400, easing: Easing.out(Easing.quad) }),
      -1,
      false,
    );
    return () => cancelAnimation(progress);
  }, [animate, progress]);

  const halo = useAnimatedStyle(() => ({
    opacity: 0.55 * (1 - progress.value),
    transform: [{ scale: 1 + progress.value * 1.4 }],
  }));

  return (
    <View
      style={{ width: size, height: size }}
      className="items-center justify-center"
      importantForAccessibility="no-hide-descendants"
    >
      {animate ? (
        <Animated.View
          style={[
            {
              position: "absolute",
              width: size,
              height: size,
              borderRadius: size / 2,
              backgroundColor: color,
            },
            halo,
          ]}
        />
      ) : null}
      <View
        style={{
          width: size,
          height: size,
          borderRadius: size / 2,
          backgroundColor: filled ? color : "transparent",
          borderWidth: filled ? 0 : 1.5,
          borderColor: color,
        }}
      />
    </View>
  );
}

type PullRequest = NonNullable<Session["pull_request"]>;

/** GitHub's pull request colors and glyphs, by state. */
export function pullRequestStyle(state: string) {
  switch (state) {
    case "merged":
      return { color: seriesColors[7], icon: GitMerge, label: "merged" };
    case "closed":
      return {
        color: themeColors.destructive,
        icon: GitPullRequestClosed,
        label: "closed",
      };
    case "draft":
      return {
        color: themeColors.mutedForeground,
        icon: GitPullRequestDraft,
        label: "draft",
      };
    default:
      return {
        color: themeColors.statusReady,
        icon: GitPullRequest,
        label: "open",
      };
  }
}

/** Inline "#42" pull request mark, tinted by state. */
export function PullRequestMark({ pr }: { pr: PullRequest }) {
  const { color, icon: Icon } = pullRequestStyle(pr.state);
  return (
    <HStack className="items-center gap-1">
      <Icon size={11} strokeWidth={2} color={color} />
      <Text className="font-mono text-[11px]" style={{ color }}>
        #{pr.number}
      </Text>
    </HStack>
  );
}
