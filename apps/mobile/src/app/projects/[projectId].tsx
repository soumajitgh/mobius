import { useLocalSearchParams } from "expo-router";

import { ProjectScreen } from "@/features/projects";

export default function ProjectRoute() {
  const { projectId, filter } = useLocalSearchParams<{
    projectId: string;
    filter?: string;
  }>();
  return (
    <ProjectScreen
      key={projectId}
      projectId={projectId}
      initialFilter={filter === "active" ? "active" : "all"}
    />
  );
}
