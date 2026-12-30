import { useEffect, useRef, useState, type ReactNode } from "react";
import { View } from "react-native";
import Animated, {
  useAnimatedProps,
  useAnimatedStyle,
  useReducedMotion,
  useSharedValue,
  withSpring,
  withTiming,
  type SharedValue,
} from "react-native-reanimated";
import Svg, { Path } from "react-native-svg";

import { themeColors } from "@/core/theme/tokens";

export type ScanTarget = {
  x: number;
  y: number;
  width: number;
  height: number;
};

// The cutout and the brackets share one center of curvature, so the
// bracket's inner edge follows the cutout's rounded corner exactly.
const HOLE_RADIUS = 18;
const STROKE = 6;
const BRACKET_RADIUS = HOLE_RADIUS + STROKE / 2; // Radius of the stroke's center line.
const ARM = 38; // Bracket arm length, measured from the outer edge of the stroke.
const IDLE_SCALE = 0.64;
const SPRING = { damping: 18, stiffness: 200, mass: 0.9 };

const AnimatedPath = Animated.createAnimatedComponent(Path);

const FOOTER_GAP = 12;

/**
 * Fills the available width with the largest square that fits, so the scanner
 * stays 1:1 and shrinks on short screens instead of making the page scroll.
 * The footer sits directly under the square; leftover height goes below it.
 */
export function SquareFit({
  children,
  footer,
}: {
  children: ReactNode;
  footer?: ReactNode;
}) {
  const [area, setArea] = useState({ width: 0, height: 0 });
  const [footerHeight, setFooterHeight] = useState(0);
  const reserved = footer ? footerHeight + FOOTER_GAP : 0;
  const side = Math.floor(Math.min(area.width, area.height - reserved));

  return (
    <View
      className="w-full flex-1"
      onLayout={({ nativeEvent: { layout } }) =>
        setArea({ width: layout.width, height: layout.height })
      }
    >
      {side > 0 ? (
        <View style={{ width: side, height: side, alignSelf: "center" }}>
          {children}
        </View>
      ) : null}
      {footer ? (
        <View
          style={{ marginTop: FOOTER_GAP }}
          onLayout={({ nativeEvent: { layout } }) =>
            setFooterHeight(layout.height)
          }
        >
          {footer}
        </View>
      ) : null}
    </View>
  );
}

/**
 * Finder in the style of messaging-app QR scanners: the camera outside the
 * frame is dimmed, the corners spring into place on open and, once a code is
 * read, snap onto the code (or tighten around the center when the platform
 * reports no usable bounds).
 */
export function ScannerFrame({
  locked,
  target,
}: {
  locked: boolean;
  target: ScanTarget | null;
}) {
  const reducedMotion = useReducedMotion();
  const [size, setSize] = useState(0);
  const shown = useRef(false);

  const cx = useSharedValue(0);
  const cy = useSharedValue(0);
  const side = useSharedValue(0);
  const dim = useSharedValue(0);
  const appear = useSharedValue(0);

  useEffect(() => {
    if (size === 0) return;
    if (!shown.current) {
      // Entrance: start wide and transparent, then settle on the idle frame.
      shown.current = true;
      cx.set(size / 2);
      cy.set(size / 2);
      side.set(size * 0.94);
      appear.set(reducedMotion ? 1 : withTiming(1, { duration: 240 }));
    }

    let next = { x: size / 2, y: size / 2, s: size * IDLE_SCALE };
    if (locked) {
      next = lockOn(target, size) ?? { ...next, s: size * IDLE_SCALE * 0.8 };
    }
    const move = (value: number) =>
      reducedMotion
        ? withTiming(value, { duration: 0 })
        : withSpring(value, SPRING);
    cx.set(move(next.x));
    cy.set(move(next.y));
    side.set(move(next.s));
    dim.set(withTiming(locked ? 0.7 : 0.5, { duration: 220 }));
  }, [locked, target, size, reducedMotion, cx, cy, side, dim, appear]);

  const overlayProps = useAnimatedProps(() => {
    const s = side.get();
    return {
      d: cutoutPath(size, cx.get() - s / 2, cy.get() - s / 2, s),
      fillOpacity: dim.get() * appear.get(),
    };
  }, [size]);

  return (
    <View
      pointerEvents="none"
      className="absolute inset-0"
      onLayout={({ nativeEvent: { layout } }) => setSize(layout.width)}
    >
      {size > 0 ? (
        <>
          <Svg width={size} height={size} style={{ position: "absolute" }}>
            <AnimatedPath
              fill="#000"
              fillRule="evenodd"
              animatedProps={overlayProps}
            />
          </Svg>
          {[0, 1, 2, 3].map((corner) => (
            <Corner
              key={corner}
              corner={corner}
              cx={cx}
              cy={cy}
              side={side}
              appear={appear}
            />
          ))}
        </>
      ) : null}
    </View>
  );
}

// The top-left bracket, drawn in an ARM x ARM box whose inner corner sits on
// the cutout corner. The others rotate it 90° at a time, clockwise.
const s = STROKE / 2;
const BRACKET_PATH =
  `M${s} ${ARM} V${s + BRACKET_RADIUS} ` +
  `A${BRACKET_RADIUS} ${BRACKET_RADIUS} 0 0 1 ${s + BRACKET_RADIUS} ${s} H${ARM}`;

function Corner({
  corner,
  cx,
  cy,
  side,
  appear,
}: {
  corner: number;
  cx: SharedValue<number>;
  cy: SharedValue<number>;
  side: SharedValue<number>;
  appear: SharedValue<number>;
}) {
  const style = useAnimatedStyle(() => {
    // The stroke's inner edge lies on the cutout edge.
    const half = side.get() / 2 + STROKE;
    const right = corner === 1 || corner === 2;
    const bottom = corner === 2 || corner === 3;
    return {
      opacity: appear.get(),
      transform: [
        { translateX: right ? cx.get() + half - ARM : cx.get() - half },
        { translateY: bottom ? cy.get() + half - ARM : cy.get() - half },
        { rotate: `${corner * 90}deg` },
      ],
    };
  });

  return (
    <Animated.View
      style={[
        { position: "absolute", left: 0, top: 0, width: ARM, height: ARM },
        style,
      ]}
    >
      <Svg width={ARM} height={ARM}>
        <Path
          d={BRACKET_PATH}
          fill="none"
          stroke={themeColors.primary}
          strokeWidth={STROKE}
          strokeLinecap="round"
        />
      </Svg>
    </Animated.View>
  );
}

// A square around the code, or null when the reported bounds are unusable.
function lockOn(target: ScanTarget | null, size: number) {
  if (!target || target.width < 8 || target.height < 8) return null;
  const x = target.x + target.width / 2;
  const y = target.y + target.height / 2;
  if (x < 0 || y < 0 || x > size || y > size) return null;
  const s = Math.min(
    Math.max(Math.max(target.width, target.height) * 1.12, size * 0.28),
    size * 0.84,
  );
  const margin = s / 2 + STROKE;
  const clamp = (v: number) => Math.min(Math.max(v, margin), size - margin);
  return { x: clamp(x), y: clamp(y), s };
}

// The full viewport with a rounded square hole, filled with the even-odd rule.
function cutoutPath(size: number, x: number, y: number, side: number) {
  "worklet";
  const r = HOLE_RADIUS;
  const e = x + side;
  const b = y + side;
  return (
    `M0 0H${size}V${size}H0Z ` +
    `M${x + r} ${y}H${e - r}A${r} ${r} 0 0 1 ${e} ${y + r}V${b - r}` +
    `A${r} ${r} 0 0 1 ${e - r} ${b}H${x + r}A${r} ${r} 0 0 1 ${x} ${b - r}` +
    `V${y + r}A${r} ${r} 0 0 1 ${x + r} ${y}Z`
  );
}
