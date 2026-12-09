import { ScrollView } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { BrandLogo } from "@/components/brand-logo";
import { Heading } from "@/components/ui/heading";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";

export function HomeScreen() {
  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <HStack className="h-12 items-center border-b border-border bg-sidebar px-5">
        <BrandLogo />
      </HStack>

      <ScrollView
        className="flex-1"
        contentContainerClassName="gap-5 p-5 pb-8"
        showsVerticalScrollIndicator={false}
      >
        <VStack space="xs">
          <Heading size="xl" className="font-sans-semibold tracking-tight">
            Home
          </Heading>
          <Text className="text-sm text-muted-foreground">
            Welcome to Mobius.
          </Text>
        </VStack>
      </ScrollView>
    </SafeAreaView>
  );
}
