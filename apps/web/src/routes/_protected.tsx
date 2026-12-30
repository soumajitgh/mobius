import { createFileRoute } from "@tanstack/react-router";
import { ProtectedRoute } from "@/features/auth";

export const Route = createFileRoute("/_protected")({
  component: ProtectedLayout,
});

function ProtectedLayout() {
  return <ProtectedRoute />;
}
