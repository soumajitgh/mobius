import { createFileRoute } from "@tanstack/react-router";
import { LLMOnboardingPage } from "@/features/onboarding";

export const Route = createFileRoute("/_onboarding/onboarding/llm")({
  component: LLMOnboardingPage,
});
