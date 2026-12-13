import { useState } from "react";
import { Alert, Pressable, View } from "react-native";

import { useOnline } from "@/components/list-layout";
import { Text } from "@/components/ui/text";
import { useAuth } from "@/core/auth/auth-context";

import { SettingRow, SettingSheet } from "./settings-layout";

function Detail({ label, value }: { label: string; value: string }) {
  return (
    <View className="gap-1 py-3">
      <Text className="text-[13px] text-muted-foreground">{label}</Text>
      <Text selectable className="text-[15px] text-foreground">
        {value}
      </Text>
    </View>
  );
}

export function ConnectionSetting() {
  const { account, session, unpair } = useAuth();
  const online = useOnline();
  const [open, setOpen] = useState(false);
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
    <>
      <SettingRow
        title={account?.email || "Paired server"}
        description={session.serverUrl}
        value={unpairing ? "Unpairing…" : online ? "Paired" : "Offline"}
        onPress={() => setOpen(true)}
      />
      {open && (
        <SettingSheet title="Connection" close={() => setOpen(false)}>
          {account?.email && <Detail label="Account" value={account.email} />}
          <Detail label="Server" value={session.serverUrl} />
          <Pressable
            accessibilityRole="button"
            disabled={unpairing}
            accessibilityState={{ disabled: unpairing, busy: unpairing }}
            onPress={confirmUnpair}
            className="mt-3 min-h-14 justify-center border-t border-border active:opacity-60"
          >
            <Text className="font-sans-medium text-[15px] text-destructive">
              {unpairing ? "Unpairing…" : "Unpair device"}
            </Text>
          </Pressable>
        </SettingSheet>
      )}
    </>
  );
}
