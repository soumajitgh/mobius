import { createFileRoute } from "@tanstack/react-router";
import { ProtectedRoute } from "@/features/auth";
import { AdminShell } from "@/features/navigation";

export const Route = createFileRoute("/_protected")({
  component: ProtectedLayout,
});

function ProtectedLayout() {
  return (
    <ProtectedRoute>
      <AdminShell />
    </ProtectedRoute>
  );
}
