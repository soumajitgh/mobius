import { Star, StarOff, Trash2 } from "lucide-react-native";
import { useMemo, useState, type ReactNode } from "react";
import { Animated, PanResponder, View } from "react-native";
import { themeColors } from "@/core/theme/tokens";

const threshold = 76;

// Only capture deliberate horizontal movement, leaving scroll and long press
// to the list. Deletion always goes through the same confirmation as the menu.
export function SwipeRow({
  children,
  starred,
  onStar,
  onDelete,
  disabled,
}: {
  children: ReactNode;
  starred: boolean;
  onStar: () => void;
  onDelete: () => void;
  disabled: boolean;
}) {
  const [x] = useState(() => new Animated.Value(0));
  const gesture = useMemo(() => {
    const reset = () =>
      Animated.spring(x, {
        toValue: 0,
        useNativeDriver: true,
        overshootClamping: true,
      }).start();
    return PanResponder.create({
      onMoveShouldSetPanResponderCapture: (_, g) =>
        !disabled && Math.abs(g.dx) > 12 && Math.abs(g.dx) > 2 * Math.abs(g.dy),
      onPanResponderMove: (_, g) =>
        x.setValue(Math.min(100, Math.max(-100, g.dx))),
      onPanResponderTerminate: reset,
      onPanResponderRelease: (_, g) => {
        reset();
        if (disabled) return;
        if (g.dx >= threshold) onStar();
        if (g.dx <= -threshold) onDelete();
      },
    });
  }, [disabled, onStar, onDelete, x]);
  const Pin = starred ? StarOff : Star;
  return (
    <View className="overflow-hidden" {...gesture.panHandlers}>
      <Animated.View
        pointerEvents="none"
        style={{
          position: "absolute",
          inset: 0,
          flexDirection: "row",
          alignItems: "center",
          justifyContent: "space-between",
          paddingHorizontal: 16,
          opacity: x.interpolate({
            inputRange: [-threshold, 0, threshold],
            outputRange: [1, 0, 1],
            extrapolate: "clamp",
          }),
        }}
      >
        <Pin size={19} color={themeColors.statusQueued} />
        <Trash2 size={19} color={themeColors.destructive} />
      </Animated.View>
      <Animated.View
        style={{
          backgroundColor: themeColors.background,
          transform: [{ translateX: x }],
        }}
      >
        {children}
      </Animated.View>
    </View>
  );
}
