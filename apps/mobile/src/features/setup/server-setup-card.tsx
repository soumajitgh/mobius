import * as Linking from "expo-linking";
import { ArrowUpRight } from "lucide-react-native";
import { useEffect } from "react";
import { Pressable, View } from "react-native";
import Animated, {
  cancelAnimation,
  Easing,
  useAnimatedStyle,
  useReducedMotion,
  useSharedValue,
  withRepeat,
  withTiming,
  type SharedValue,
} from "react-native-reanimated";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import Svg, {
  Circle,
  Defs,
  Path,
  RadialGradient,
  Rect,
  Stop,
} from "react-native-svg";

import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { VStack } from "@/shared/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

// Fixed by the `slug` front matter in apps/marketing/docs/guides/set-up-server.md.
const SERVER_SETUP_DOCS_URL = "https://mobius.soumajit.dev/docs/setup";

const ink = themeColors.primaryForeground;
const highlight = themeColors.primary;

const steps = ["Set up the server", "Pair the account"];

/** Edge-to-edge panel at the bottom of the scanner that links to the setup guide. */
export function ServerSetupCard() {
  const insets = useSafeAreaInsets();
  const reducedMotion = useReducedMotion();
  const drift = useSharedValue(0);

  useEffect(() => {
    if (reducedMotion) return;
    drift.set(
      withRepeat(
        withTiming(1, { duration: 8000, easing: Easing.inOut(Easing.sin) }),
        -1,
        true,
      ),
    );
    return () => cancelAnimation(drift);
  }, [drift, reducedMotion]);

  return (
    <Pressable
      accessibilityRole="link"
      accessibilityLabel="New to Mobius? Open the server setup guide"
      onPress={() => void Linking.openURL(SERVER_SETUP_DOCS_URL)}
      className="overflow-hidden rounded-t-[28px] border-t active:opacity-90"
      style={{
        backgroundColor: themeColors.card,
        borderColor: `${highlight}66`,
        paddingBottom: insets.bottom + 20,
      }}
    >
      <Blob
        drift={drift}
        color={highlight}
        opacity={0.14}
        size={320}
        x={-120}
        y={-150}
        dx={70}
        dy={30}
      />
      <Blob
        drift={drift}
        color={themeColors.mutedForeground}
        opacity={0.1}
        size={360}
        x={170}
        y={40}
        dx={-80}
        dy={-40}
      />
      <BackgroundIllustration />

      <VStack className="gap-5 px-6 pt-7">
        <HStack className="items-center justify-between gap-3">
          <Text
            numberOfLines={1}
            adjustsFontSizeToFit
            className="flex-shrink font-sans-bold text-[34px] leading-[40px] tracking-tighter"
            style={{ color: highlight }}
          >
            New to Mobius?
          </Text>
          <HStack
            className="items-center gap-1 rounded-full px-4 py-2.5"
            style={{ backgroundColor: highlight }}
          >
            <Text className="font-sans-bold text-base" style={{ color: ink }}>
              Guide
            </Text>
            <ArrowUpRight color={ink} size={17} strokeWidth={2.75} />
          </HStack>
        </HStack>

        <VStack className="gap-3.5">
          {steps.map((step, index) => (
            <HStack key={step} className="items-center gap-3">
              <View
                className="h-9 w-9 items-center justify-center rounded-full"
                style={{ backgroundColor: highlight }}
              >
                <Text
                  className="font-mono-bold text-base"
                  style={{ color: ink }}
                >
                  {index + 1}
                </Text>
              </View>
              <Text
                numberOfLines={1}
                className="flex-1 font-sans-bold text-xl tracking-tight text-foreground"
              >
                {step}
              </Text>
            </HStack>
          ))}
        </VStack>
      </VStack>
    </Pressable>
  );
}

// A soft radial glow that drifts with the shared progress value.
function Blob({
  drift,
  color,
  opacity,
  size,
  x,
  y,
  dx,
  dy,
}: {
  drift: SharedValue<number>;
  color: string;
  opacity: number;
  size: number;
  x: number;
  y: number;
  dx: number;
  dy: number;
}) {
  const style = useAnimatedStyle(() => ({
    transform: [
      { translateX: drift.get() * dx },
      { translateY: drift.get() * dy },
      { scale: 1 + drift.get() * 0.12 },
    ],
  }));
  const id = `blob-${color.slice(1)}`;
  return (
    <Animated.View
      pointerEvents="none"
      style={[
        { position: "absolute", left: x, top: y, width: size, height: size },
        style,
      ]}
    >
      <Svg width={size} height={size}>
        <Defs>
          <RadialGradient id={id} cx="50%" cy="50%" r="50%">
            <Stop offset="0" stopColor={color} stopOpacity={opacity} />
            <Stop offset="1" stopColor={color} stopOpacity={0} />
          </RadialGradient>
        </Defs>
        <Rect width={size} height={size} fill={`url(#${id})`} />
      </Svg>
    </Animated.View>
  );
}

// Line art of a server linked to a phone, set large and faint behind the content.
function BackgroundIllustration() {
  return (
    <View
      pointerEvents="none"
      style={{
        position: "absolute",
        right: -28,
        top: 54,
        opacity: 0.14,
        transform: [{ rotate: "-8deg" }],
      }}
    >
      <Svg width={210} height={210} viewBox="0 0 96 96">
        <Path
          d="M27 34 C 27 12, 71 10, 71 26"
          fill="none"
          stroke={highlight}
          strokeWidth={2}
          strokeDasharray="3 3"
          strokeLinecap="round"
        />
        <Circle cx="49" cy="17" r="2.5" fill={highlight} />
        <Rect
          x="10"
          y="34"
          width="34"
          height="40"
          rx="6"
          fill="none"
          stroke={highlight}
          strokeWidth={2}
        />
        <Rect x="16" y="42" width="22" height="8" rx="2" fill={highlight} />
        <Rect x="16" y="56" width="22" height="8" rx="2" fill={highlight} />
        <Rect
          x="58"
          y="26"
          width="28"
          height="50"
          rx="6"
          fill="none"
          stroke={highlight}
          strokeWidth={2}
        />
        <Rect x="63" y="40" width="8" height="8" rx="1.5" fill={highlight} />
        <Rect x="73" y="40" width="8" height="8" rx="1.5" fill={highlight} />
        <Rect x="63" y="50" width="8" height="8" rx="1.5" fill={highlight} />
        <Rect
          x="73"
          y="50"
          width="3.5"
          height="3.5"
          rx="0.8"
          fill={highlight}
        />
        <Rect
          x="77.5"
          y="54.5"
          width="3.5"
          height="3.5"
          rx="0.8"
          fill={highlight}
        />
      </Svg>
    </View>
  );
}
