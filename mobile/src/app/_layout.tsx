import "../../global.css";

import {
  Geist_400Regular,
  Geist_500Medium,
  Geist_600SemiBold,
  Geist_700Bold,
  Geist_800ExtraBold,
} from "@expo-google-fonts/geist";
import {
  GeistMono_400Regular,
  GeistMono_500Medium,
  GeistMono_600SemiBold,
  GeistMono_700Bold,
} from "@expo-google-fonts/geist-mono";
import { useFonts } from "expo-font";
import { SplashScreen, Stack } from "expo-router";
import { useEffect } from "react";
import { StatusBar } from "react-native";
import { SafeAreaProvider } from "react-native-safe-area-context";

import { GluestackUIProvider } from "@/shared/ui/gluestack-ui-provider";
import { ApiProvider } from "@/core/providers/api-provider";

import { AuthProvider, useAuth } from "@/core/auth/auth-context";
import { SettingsProvider } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

void SplashScreen.preventAutoHideAsync();

function RootNavigator({ fontsReady }: { fontsReady: boolean }) {
  const { status } = useAuth();
  const ready = fontsReady && status !== "loading";

  useEffect(() => {
    if (ready) {
      void SplashScreen.hideAsync();
    }
  }, [ready]);

  if (!ready) {
    return null;
  }

  return (
    <Stack
      screenOptions={{
        headerShown: false,
        contentStyle: { backgroundColor: themeColors.background },
      }}
    >
      <Stack.Protected guard={status === "paired"}>
        <Stack.Screen name="(tabs)" />
        <Stack.Screen name="projects/index" />
        <Stack.Screen name="projects/[projectId]" />
        <Stack.Screen name="sessions/[sessionId]" />
      </Stack.Protected>
      <Stack.Protected guard={status === "unpaired"}>
        <Stack.Screen name="setup" />
      </Stack.Protected>
    </Stack>
  );
}

export default function RootLayout() {
  const [fontsLoaded, fontError] = useFonts({
    Geist_400Regular,
    Geist_500Medium,
    Geist_600SemiBold,
    Geist_700Bold,
    Geist_800ExtraBold,
    GeistMono_400Regular,
    GeistMono_500Medium,
    GeistMono_600SemiBold,
    GeistMono_700Bold,
  });

  const fontsReady = fontsLoaded || Boolean(fontError);

  return (
    <SafeAreaProvider>
      <GluestackUIProvider mode="dark">
        <StatusBar barStyle="light-content" />
        <SettingsProvider>
          <AuthProvider>
            <ApiProvider>
              <RootNavigator fontsReady={fontsReady} />
            </ApiProvider>
          </AuthProvider>
        </SettingsProvider>
      </GluestackUIProvider>
    </SafeAreaProvider>
  );
}
