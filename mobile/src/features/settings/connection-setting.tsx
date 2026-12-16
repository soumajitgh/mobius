import { useState } from "react";
import { View } from "react-native";

import { useOnline } from "@/shared/components/list-layout";
import { Text } from "@/shared/ui/text";
import { useAuth } from "@/core/auth/auth-context";

import { SettingRow, SettingSheet } from "./settings-layout";

export function Detail({
  label,
  value,
  mono = false,
}: {
  label: string;
  value: string;
  mono?: boolean;
}) {
  return (
    <View className="gap-1 py-3">
      <Text className="text-[13px] text-muted-foreground">{label}</Text>
      <Text
        selectable
        className={`text-[15px] text-foreground ${mono ? "font-mono" : ""}`}
      >
        {value}
      </Text>
    </View>
  );
}

export function ConnectionSetting() {
  const { account, session } = useAuth();
  const online = useOnline();
  const [open, setOpen] = useState(false);

  if (!session) return null;
  return (
    <>
      <SettingRow
        title={account?.email || "Paired server"}
        description={session.serverUrl}
        value={online ? "Paired" : "Offline"}
        onPress={() => setOpen(true)}
      />
      {open && (
        <SettingSheet title="Connection" close={() => setOpen(false)}>
          {account?.email && <Detail label="Account" value={account.email} />}
          <Detail label="Server" value={session.serverUrl} mono />
          <Text className="py-3 text-[13px] leading-5 text-muted-foreground">
            To disconnect, go to Danger zone → Unpair device.
          </Text>
        </SettingSheet>
      )}
    </>
  );
}
