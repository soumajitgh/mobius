import { ScrollView, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import Svg, { Defs, LinearGradient, Path, Stop } from "react-native-svg";

import { BrandLogo } from "@/components/brand-logo";
import { Text } from "@/components/ui/text";

// Each contour follows the twist twice to return to its starting edge.
const ribbon = Array.from({ length: 15 }, (_, i) => {
  const width = 4 + i * 2.75;
  return Array.from({ length: 193 }, (_, step) => {
    const t = (step * Math.PI) / 48;
    const r = 87 + width * Math.cos(t / 2);
    const x = r * Math.cos(t);
    const y = r * Math.sin(t) * 0.55 + width * Math.sin(t / 2) * 0.84;
    return `${step ? "L" : "M"}${x.toFixed(1)} ${y.toFixed(1)}`;
  }).join("");
}).join("");

export function HomeScreen() {
  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <ScrollView
        contentContainerClassName="flex-grow items-center justify-center px-6 pt-8 pb-20"
        showsVerticalScrollIndicator={false}
      >
        <View
          className="aspect-[3/2] w-full max-w-[320px]"
          importantForAccessibility="no-hide-descendants"
        >
          <Svg width="100%" height="100%" viewBox="-138 -96 300 200">
            <Defs>
              <LinearGradient id="ribbon" x1="0%" y1="0%" x2="85%" y2="100%">
                <Stop offset="0" stopColor="#e6e8fa" />
                <Stop offset="0.45" stopColor="#767eab" />
                <Stop offset="0.72" stopColor="#444968" />
                <Stop offset="1" stopColor="#b3baf0" />
              </LinearGradient>
            </Defs>
            <Path
              d={ribbon}
              fill="none"
              stroke="url(#ribbon)"
              strokeWidth={0.85}
              transform="rotate(-20)"
            />
          </Svg>
        </View>
        <Text className="mt-5 font-sans-medium text-sm text-muted-foreground">
          Welcome to
        </Text>
        <BrandLogo size={44} style={{ lineHeight: 54 }} />
      </ScrollView>
    </SafeAreaView>
  );
}
