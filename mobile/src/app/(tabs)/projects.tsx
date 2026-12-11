import { Folder } from "lucide-react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { PageTitle } from "@/components/page-title";
import { Box } from "@/components/ui/box";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

export default function ProjectsScreen() {
  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <VStack className="flex-1 px-4 pt-3 pb-8" space="md">
        <PageTitle>projects</PageTitle>
        <Box className="items-center justify-center gap-3 rounded-xl border border-dashed border-border bg-card/40 px-6 py-12">
          <Folder
            color={themeColors.mutedForeground}
            size={28}
            strokeWidth={1.6}
          />
          <VStack className="items-center" space="xs">
            <Text className="font-sans-medium text-sm text-foreground">
              No projects yet
            </Text>
            <Text className="text-center text-xs text-muted-foreground">
              Your projects and their sessions will appear here.
            </Text>
          </VStack>
        </Box>
      </VStack>
    </SafeAreaView>
  );
}
