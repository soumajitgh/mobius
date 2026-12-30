import { createFileRoute } from "@tanstack/react-router";
import { LLMConfigPage } from "@/features/connections";

export const Route = createFileRoute("/_protected/settings/llm")({
  component: LLMConfigPage,
});
