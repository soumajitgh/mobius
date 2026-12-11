import { LogOut, Server, User } from "lucide-react-native";
import { useState } from "react";
import { Alert, Pressable } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { Box } from "@/components/ui/box";
import { Heading } from "@/components/ui/heading";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { useAuth } from "@/core/auth/auth-context";
import { themeColors } from "@/core/theme/tokens";

export default function SettingsScreen() {
  const { session, account, unpair } = useAuth();
  const [unpairing, setUnpairing] = useState(false);

  const handleUnpair = () => {
    Alert.alert(
      "Unpair device?",
      "You will need to scan the QR code or sign in again to reconnect to this server.",
      [
        { text: "Cancel", style: "cancel" },
        {
          text: "Unpair",
          style: "destructive",
          onPress: () => {
            setUnpairing(true);
            void unpair().finally(() => setUnpairing(false));
          },
        },
      ],
    );
  };

  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <Box className="border-b border-border px-5 py-3.5">
        <Heading size="md" className="font-sans-semibold tracking-tight">
          Settings
        </Heading>
      </Box>
      <VStack className="flex-1 p-5" space="lg">
        <VStack space="xs">
          <Text className="font-sans-medium text-xs tracking-wide text-muted-foreground uppercase">
            Server Connection
          </Text>
          <VStack className="divide-y divide-border rounded-xl border border-border bg-card">
            <HStack className="items-center gap-3 px-4 py-3.5">
              <Server
                color={themeColors.mutedForeground}
                size={18}
                strokeWidth={1.75}
              />
              <VStack className="min-w-0 flex-1">
                <Text className="text-xs text-muted-foreground">Server</Text>
                <Text
                  className="font-mono text-xs text-foreground"
                  numberOfLines={1}
                >
                  {session?.serverUrl ?? "Not connected"}
                </Text>
              </VStack>
              <Box className="h-2 w-2 rounded-full bg-[#3ac472]" />
            </HStack>

            {account ? (
              <HStack className="items-center gap-3 px-4 py-3.5">
                <User
                  color={themeColors.mutedForeground}
                  size={18}
                  strokeWidth={1.75}
                />
                <VStack className="min-w-0 flex-1">
                  <Text className="text-xs text-muted-foreground">Account</Text>
                  <Text
                    className="font-sans-medium text-xs text-foreground"
                    numberOfLines={1}
                  >
                    {account.email}
                  </Text>
                </VStack>
              </HStack>
            ) : null}
          </VStack>
        </VStack>

        <Pressable
          onPress={handleUnpair}
          disabled={unpairing}
          className={`flex-row items-center justify-center gap-2 rounded-xl border border-destructive/30 bg-destructive/10 py-3 ${
            unpairing ? "opacity-60" : "active:opacity-80"
          }`}
        >
          <LogOut color={themeColors.destructive} size={16} strokeWidth={2} />
          <Text className="font-sans-medium text-sm text-destructive">
            {unpairing ? "Unpairing..." : "Unpair Device"}
          </Text>
        </Pressable>
      </VStack>
    </SafeAreaView>
  );
}
