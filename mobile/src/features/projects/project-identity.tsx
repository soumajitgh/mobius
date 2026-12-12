import { GitBranch } from "lucide-react-native";

import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { themeColors } from "@/core/theme/tokens";

import type { Project } from "./use-projects";

export function ProjectIdentity({
  project,
  repo,
  detail = false,
}: {
  project: Project;
  repo: string | null;
  detail?: boolean;
}) {
  return (
    <VStack className="min-w-0 flex-1 gap-0.5">
      <Text
        accessibilityRole={detail ? "header" : undefined}
        numberOfLines={detail ? 2 : 1}
        className={`font-sans-semibold tracking-tight text-foreground ${detail ? "text-[17px] leading-[21px]" : "text-[15px] leading-5"}`}
      >
        {project.name}
      </Text>
      <HStack className="items-center gap-2">
        <Text
          className="shrink font-mono text-xs text-muted-foreground"
          numberOfLines={1}
          ellipsizeMode="middle"
        >
          {repo ?? "No repository"}
        </Text>
        {repo && project.default_branch ? (
          <HStack className="max-w-[40%] items-center gap-1">
            <GitBranch size={12} color={themeColors.mutedForeground} />
            <Text
              className="shrink font-mono text-xs text-muted-foreground"
              numberOfLines={1}
            >
              {project.default_branch}
            </Text>
          </HStack>
        ) : null}
      </HStack>
    </VStack>
  );
}
