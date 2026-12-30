import { createFileRoute } from "@tanstack/react-router";
import { GitOnboardingPage } from "@/features/onboarding";

export const Route = createFileRoute("/_onboarding/onboarding/git")({
  component: GitOnboardingPage,
});
