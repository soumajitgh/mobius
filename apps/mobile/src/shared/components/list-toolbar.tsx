import { Search, SlidersHorizontal, X } from "lucide-react-native";
import { useState } from "react";
import { Keyboard, Pressable, ScrollView, View } from "react-native";
import { BottomSheet } from "./bottom-sheet";
import * as Haptics from "expo-haptics";
import { useSettings } from "@/core/settings";
import { themeColors } from "@/core/theme/tokens";
import { SearchField } from "./search-field";
import { Text } from "../ui/text";
import { PageTitle } from "./page-title";

type Choices<T extends string> = {
  options: readonly { id: T; label: string; accessibilityLabel?: string }[];
  value: T;
  change: (value: T) => void;
};

function ChoicesList<T extends string>({
  title,
  options,
  value,
  change,
}: Choices<T> & { title: string }) {
  const { settings } = useSettings();
  return (
    <View className="gap-3">
      <Text className="font-sans-medium text-xs text-muted-foreground">
        {title}
      </Text>
      <View className="flex-row flex-wrap gap-2">
        {options.map((option) => (
          <Pressable
            key={option.id}
            accessibilityRole="radio"
            accessibilityLabel={option.accessibilityLabel ?? option.label}
            accessibilityState={{ checked: option.id === value }}
            onPress={() => {
              if (settings.hapticsEnabled)
                void Haptics.selectionAsync().catch(() => undefined);
              change(option.id);
            }}
            className={`min-h-11 justify-center rounded-xl px-3.5 active:opacity-70 ${option.id === value ? "bg-primary" : "bg-secondary"}`}
          >
            <Text
              className={`font-sans-medium text-sm ${option.id === value ? "text-primary-foreground" : "text-foreground"}`}
            >
              {option.label}
            </Text>
          </Pressable>
        ))}
      </View>
    </View>
  );
}

export function ListToolbar<F extends string, S extends string>({
  title,
  leading,
  trailing,
  placeholder,
  search,
  onSearch,
  busy,
  filter,
  sort,
}: {
  title?: string;
  leading?: React.ReactNode;
  trailing?: React.ReactNode;
  placeholder: string;
  search: string;
  onSearch: (value: string) => void;
  busy: boolean;
  filter: Choices<F>;
  sort: Choices<S>;
}) {
  const [open, setOpen] = useState(false);
  const [typing, setTyping] = useState(Boolean(search));

  const filtered = filter.value !== filter.options[0].id;
  const sorted = sort.value !== sort.options[0].id;
  const changed = filtered || sorted;
  const summary = [
    filtered && filter.options.find((o) => o.id === filter.value)?.label,
    sorted && sort.options.find((o) => o.id === sort.value)?.label,
  ]
    .filter(Boolean)
    .join(" · ");
  return (
    <View className="border-b border-border px-4 py-2">
      <View className="min-h-11 flex-row items-center gap-1">
        {!typing && leading}
        {typing || !title ? (
          <SearchField
            autoFocus={typing}
            value={search}
            onChangeText={onSearch}
            placeholder={placeholder}
            busy={busy}
          />
        ) : (
          <PageTitle className="flex-1">{title}</PageTitle>
        )}
        {!typing && trailing}
        {title ? (
          <Pressable
            accessibilityRole="button"
            accessibilityLabel={typing ? "Close search" : placeholder}
            onPress={() => {
              onSearch("");
              setTyping(!typing);
            }}
            className="h-11 w-11 items-center justify-center active:opacity-60"
          >
            {typing ? (
              <X size={19} color={themeColors.foreground} />
            ) : (
              <Search size={20} color={themeColors.foreground} />
            )}
          </Pressable>
        ) : null}
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Filter and sort"
          onPress={() => {
            Keyboard.dismiss();
            setOpen(true);
          }}
          className="h-11 w-11 items-center justify-center active:opacity-60"
        >
          <SlidersHorizontal
            size={19}
            color={changed ? themeColors.primary : themeColors.foreground}
          />
        </Pressable>
      </View>
      {changed ? (
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Reset filter and sort"
          onPress={() => {
            filter.change(filter.options[0].id);
            sort.change(sort.options[0].id);
          }}
          className="min-h-9 flex-row items-center gap-2"
        >
          <Text className="shrink text-xs text-primary">{summary}</Text>
          <X size={13} color={themeColors.primary} />
        </Pressable>
      ) : null}
      {open ? (
        <BottomSheet close={() => setOpen(false)}>
          <View className="min-h-16 flex-row items-center justify-between">
            <Text className="font-sans-semibold text-lg">Filter and sort</Text>
            <Pressable
              accessibilityRole="button"
              onPress={() => setOpen(false)}
              className="min-h-11 justify-center"
            >
              <Text className="font-sans-semibold text-sm text-primary">
                Done
              </Text>
            </Pressable>
          </View>
          <ScrollView contentContainerClassName="gap-6 pb-3">
            <ChoicesList title="Show" {...filter} />
            <ChoicesList title="Sort by" {...sort} />
          </ScrollView>
        </BottomSheet>
      ) : null}
    </View>
  );
}
