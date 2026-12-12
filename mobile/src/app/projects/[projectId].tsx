import { useLocalSearchParams } from "expo-router";

import { ProjectScreen } from "@/features/projects/project-screen";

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
