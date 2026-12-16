import type { components } from "@/core/api/generated";
import { Check, Star, X } from "lucide-react-native";
import { useMemo, useState } from "react";
import {
  Pressable,
  SectionList,
  View,
  useWindowDimensions,
} from "react-native";
import { BottomSheet } from "@/shared/components/bottom-sheet";
import { SearchField } from "@/shared/components/search-field";
import { Text } from "@/shared/ui/text";
import { themeColors } from "@/core/theme/tokens";
import { useModelStar } from "./use-models";
import { modelSections, providerName } from "./model-options";
type LLMProfile = components["schemas"]["LLMProfile"];
type Session = components["schemas"]["Session"];

export function ModelPicker({
  profiles,
  title = "Choose model",
  harness,
  value,
  close,
  onChange,
  loading,
  failed,
  retry,
}: {
  profiles: readonly LLMProfile[];
  title?: string;
  harness?: Session["harness_kind"];
  value?: string | null;
  close: () => void;
  onChange: (id: string) => void;
  loading?: boolean;
  failed?: boolean;
  retry?: () => void;
}) {
  const star = useModelStar();
  const [query, setQuery] = useState("");
  const { height } = useWindowDimensions();
  const sections = useMemo(
    () => modelSections(profiles, query, harness),
    [profiles, query, harness],
  );
  const connections = useMemo(() => {
    const ids = new Map<string, Set<string>>();
    for (const p of profiles) {
      const set = ids.get(p.provider) ?? new Set<string>();
      set.add(p.connection_id);
      ids.set(p.provider, set);
    }
    return ids;
  }, [profiles]);
  return (
    <BottomSheet close={close}>
      <View style={{ height: height * 0.74, flexShrink: 1 }}>
        <View className="flex-row items-center justify-between pt-2">
          <Text className="font-sans-semibold text-lg text-foreground">
            {title}
          </Text>
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Close model picker"
            onPress={close}
            className="h-12 w-12 items-end justify-center"
          >
            <X size={20} color={themeColors.mutedForeground} />
          </Pressable>
        </View>
        <View className="flex-row rounded-xl border border-input my-2">
          <SearchField
            placeholder="Search models or providers"
            value={query}
            onChangeText={setQuery}
            busy={loading}
          />
        </View>
        {failed && (
          <Pressable
            accessibilityRole="button"
            onPress={retry}
            className="py-3"
          >
            <Text className="text-primary">Couldn’t refresh models. Retry</Text>
          </Pressable>
        )}
        {star.isError && (
          <Text accessibilityRole="alert" className="py-2 text-destructive">
            Couldn’t save the star. Try again.
          </Text>
        )}
        <SectionList
          sections={sections}
          keyExtractor={(p) => p.id}
          keyboardShouldPersistTaps="handled"
          keyboardDismissMode="on-drag"
          stickySectionHeadersEnabled
          renderSectionHeader={({ section }) => (
            <View className="flex-row items-center gap-3 bg-card pb-2 pt-4">
              <Text
                accessibilityRole="header"
                className="font-sans-medium text-[13px] text-muted-foreground"
              >
                {section.title}
              </Text>
              <View className="h-px flex-1 bg-input" />
            </View>
          )}
          renderItem={({ item: p }) => {
            const selected = p.id === value;
            const detail = [
              p.starred && providerName(p.provider),
              (connections.get(p.provider)?.size ?? 0) > 1 &&
                (p.connection_name || p.connection_id),
              p.name !== p.model && p.name,
              p.thinking && p.thinking + " thinking",
              p.is_default && "Default",
            ]
              .filter(Boolean)
              .join(" · ");
            return (
              <View
                className={`flex-row items-center rounded-xl ${selected ? "bg-secondary" : ""}`}
              >
                <Pressable
                  accessibilityRole="radio"
                  accessibilityState={{ checked: selected }}
                  className="min-h-12 flex-1 flex-row items-center gap-3 pl-3 py-3 active:opacity-60"
                  onPress={() => {
                    close();
                    if (!selected) onChange(p.id);
                  }}
                >
                  <View className="flex-1 gap-0.5">
                    <Text className="font-sans-medium text-[15px] leading-5 text-foreground">
                      {p.model}
                    </Text>
                    {detail ? (
                      <Text className="text-[13px] leading-5 text-muted-foreground">
                        {detail}
                      </Text>
                    ) : null}
                  </View>
                  {selected && <Check size={19} color={themeColors.primary} />}
                </Pressable>
                <Pressable
                  accessibilityRole="button"
                  accessibilityLabel={`${p.starred ? "Unstar" : "Star"} ${p.model} on ${providerName(p.provider)}`}
                  disabled={star.isPending}
                  onPress={() => star.mutate(p)}
                  className="h-12 w-12 items-center justify-center active:opacity-60"
                >
                  <Star
                    size={18}
                    strokeWidth={1.7}
                    color={
                      p.starred
                        ? themeColors.primary
                        : themeColors.mutedForeground
                    }
                    fill={p.starred ? themeColors.primary : "none"}
                  />
                </Pressable>
              </View>
            );
          }}
          ListEmptyComponent={
            <Text
              accessibilityLiveRegion="polite"
              className="py-6 text-center text-muted-foreground"
            >
              {loading
                ? "Loading models…"
                : query.trim()
                  ? "No matching models"
                  : failed
                    ? "Models unavailable"
                    : "No compatible models. Connect a provider in the web dashboard."}
            </Text>
          }
        />
      </View>
    </BottomSheet>
  );
}
