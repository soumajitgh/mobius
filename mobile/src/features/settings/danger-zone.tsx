import { useState } from "react";
import { Alert, Pressable } from "react-native";

import { Text } from "@/components/ui/text";
import { useAuth } from "@/core/auth/auth-context";

/** Actions that disconnect this device, kept apart from routine settings. */
export function DangerZone() {
  const { session, unpair } = useAuth();
  const [unpairing, setUnpairing] = useState(false);

  const confirmUnpair = () => {
    Alert.alert(
      "Unpair device?",
      "You will need to scan the QR code or sign in again to reconnect to this server.",
      [
        { text: "Cancel", style: "cancel" },
        {
          text: "Unpair",
          style: "destructive",
          onPress: async () => {
            setUnpairing(true);
            try {
              await unpair();
            } catch {
              setUnpairing(false);
              Alert.alert("Couldn’t unpair device", "Please try again.");
            }
          },
        },
      ],
      { cancelable: true },
    );
  };

  if (!session) return null;
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityHint="Asks for confirmation before disconnecting"
      disabled={unpairing}
      accessibilityState={{ disabled: unpairing, busy: unpairing }}
      onPress={confirmUnpair}
      className="mx-4 min-h-16 justify-center gap-0.5 py-3 active:opacity-60"
    >
      <Text className="font-sans-medium text-[15px] leading-5 text-destructive">
        {unpairing ? "Unpairing…" : "Unpair device"}
      </Text>
      <Text
        className="text-[13px] leading-5 text-muted-foreground"
        numberOfLines={2}
      >
        Disconnect this phone from {session.serverUrl}.
      </Text>
    </Pressable>
  );
}
