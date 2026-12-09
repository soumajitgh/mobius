import { Folder } from "lucide-react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { Box } from "@/components/ui/box";
import { Heading } from "@/components/ui/heading";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

export default function ProjectsScreen() {
  return (
    <SafeAreaView edges={["top"]} className="flex-1 bg-background">
      <Box className="border-b border-border px-5 py-3.5">
        <Heading size="md" className="font-sans-semibold tracking-tight">
          Projects
        </Heading>
      </Box>
      <VStack className="flex-1 p-5" space="md">
        <Box className="items-center justify-center gap-3 rounded-xl border border-dashed border-border bg-card/50 px-6 py-12">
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
              Connected workspaces and sandbox builds will appear here.
            </Text>
          </VStack>
        </Box>
      </VStack>
    </SafeAreaView>
  );
}
