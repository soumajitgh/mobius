import * as Haptics from "expo-haptics";
import { Check, ChevronRight } from "lucide-react-native";
import { useCallback, useState, type ReactNode } from "react";
import { Keyboard, Pressable, ScrollView, Switch, View } from "react-native";

import { BottomSheet } from "@/shared/components/bottom-sheet";
import { Text } from "@/shared/ui/text";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";

/** Returns a light tap that respects the Haptic feedback setting. */
export function useSelectionFeedback() {
  const { settings } = useSettings();
  const enabled = settings.hapticsEnabled;
  return useCallback(() => {
    if (enabled) void Haptics.selectionAsync().catch(() => undefined);
  }, [enabled]);
}

type RowProps = {
  title: string;
  description: string;
  /** Blocks the row while its change is saving. */
  busy?: boolean;
} & (
  | { value: string; onPress: () => void }
  | { value: boolean; onChange: (next: boolean) => void }
);

export function SettingRow(props: RowProps) {
  const { title, description, value, busy = false } = props;
  const toggle = "onChange" in props;
  return (
    <Pressable
      accessibilityRole={toggle ? "switch" : "button"}
      disabled={busy}
      accessibilityState={
        toggle
          ? { checked: props.value, disabled: busy, busy }
          : { disabled: busy, busy }
      }
      onPress={() => {
        if (toggle) props.onChange(!props.value);
        else {
          Keyboard.dismiss();
          props.onPress();
        }
      }}
      className="mx-4 min-h-16 flex-row items-center gap-2 py-3 active:opacity-60"
    >
      <View className="flex-1 gap-0.5">
        <Text
          className="font-sans-medium text-[15px] leading-5 text-foreground"
          numberOfLines={1}
        >
          {title}
        </Text>
        <Text
          className="text-[13px] leading-5 text-muted-foreground"
          numberOfLines={2}
        >
          {description}
        </Text>
      </View>
      {toggle ? (
        <Switch
          accessible={false}
          importantForAccessibility="no"
          value={props.value}
          disabled={busy}
          onValueChange={props.onChange}
          trackColor={{
            false: themeColors.secondary,
            true: themeColors.primary,
          }}
          thumbColor={
            props.value ? themeColors.primaryForeground : themeColors.foreground
          }
        />
      ) : (
        <>
          <Text
            numberOfLines={2}
            className="max-w-[50%] font-sans-medium text-sm text-muted-foreground"
          >
            {value}
          </Text>
          <ChevronRight size={16} color={themeColors.mutedForeground} />
        </>
      )}
    </Pressable>
  );
}

export function SettingSheet({
  title,
  close,
  children,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
}) {
  return (
    <BottomSheet close={close}>
      <View className="min-h-16 flex-row items-center justify-between gap-3 border-b border-border">
        <Text
          accessibilityRole="header"
          className="flex-1 font-sans-semibold text-lg"
        >
          {title}
        </Text>
        <Pressable
          accessibilityRole="button"
          onPress={close}
          className="min-h-11 min-w-11 items-end justify-center active:opacity-60"
        >
          <Text className="font-sans-medium text-sm text-primary">Close</Text>
        </Pressable>
      </View>
      <ScrollView contentContainerClassName="py-2">{children}</ScrollView>
    </BottomSheet>
  );
}

export function ChoiceSetting<T extends string>({
  title,
  description,
  value,
  options,
  onChange,
  busy = false,
  footer,
}: Omit<RowProps, "value" | "onPress"> & {
  value: T;
  options: Record<T, { label: string; detail: string }>;
  onChange: (value: T) => void;
  /** Shown under the options, such as where to change what they list. */
  footer?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const close = () => setOpen(false);
  return (
    <>
      <SettingRow
        title={title}
        description={description}
        value={busy ? "Saving…" : (options[value]?.label ?? "None")}
        busy={busy}
        onPress={() => setOpen(true)}
      />
      {open && (
        <SettingSheet title={title} close={close}>
          {(Object.keys(options) as T[]).map((key) => (
            <Pressable
              key={key}
              accessibilityRole="radio"
              accessibilityState={{ checked: value === key }}
              className="min-h-16 flex-row items-center gap-3 py-3 active:opacity-60"
              onPress={() => {
                close();
                if (value !== key) onChange(key);
              }}
            >
              <View className="flex-1 gap-0.5">
                <Text className="font-sans-medium text-[15px] text-foreground">
                  {options[key].label}
                </Text>
                <Text className="text-[13px] leading-5 text-muted-foreground">
                  {options[key].detail}
                </Text>
              </View>
              <View className="w-5">
                {value === key && (
                  <Check size={19} color={themeColors.primary} />
                )}
              </View>
            </Pressable>
          ))}
          {footer}
        </SettingSheet>
      )}
    </>
  );
}
