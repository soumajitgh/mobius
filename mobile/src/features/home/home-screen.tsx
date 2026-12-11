import { ScrollView } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { PageTitle } from "@/components/page-title";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";

export function HomeScreen() {
  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <ScrollView
        className="flex-1"
        contentContainerClassName="gap-4 px-4 pt-3 pb-8"
        showsVerticalScrollIndicator={false}
      >
        <VStack space="xs">
          <PageTitle>mobius</PageTitle>
          <Text className="text-sm text-muted-foreground">
            Welcome to Mobius.
          </Text>
        </VStack>
      </ScrollView>
    </SafeAreaView>
  );
}
