import { createFileRoute } from "@tanstack/react-router";
import { OnboardingGuard, OnboardingPage } from "@/features/auth";

export const Route = createFileRoute("/_auth/onboarding")({
  component: OnboardingRoute,
});

function OnboardingRoute() {
  return (
    <OnboardingGuard>
      <OnboardingPage />
    </OnboardingGuard>
  );
}
