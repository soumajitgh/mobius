import { createFileRoute } from "@tanstack/react-router";
import { ForgotPasswordPage, PublicOnlyRoute } from "@/features/auth";

export const Route = createFileRoute("/_auth/forgot-password")({
  component: ForgotPasswordRoute,
});

function ForgotPasswordRoute() {
  return (
    <PublicOnlyRoute>
      <ForgotPasswordPage />
    </PublicOnlyRoute>
  );
}
