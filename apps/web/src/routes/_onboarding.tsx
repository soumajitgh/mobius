import { createFileRoute, Outlet } from "@tanstack/react-router";
import { ProtectedRoute } from "@/features/auth";

export const Route = createFileRoute("/_onboarding")({
  component: OnboardingLayout,
});

function OnboardingLayout() {
  return (
    <ProtectedRoute requireCompletedOnboarding={false}>
      <Outlet />
    </ProtectedRoute>
  );
}
