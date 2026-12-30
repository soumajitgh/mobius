import { createFileRoute } from "@tanstack/react-router";
import { AdminPage } from "@/features/navigation";

export const Route = createFileRoute(
  "/_protected/projects/$projectId/sessions/$sessionId",
)({
  component: SessionPlaceholder,
});

function SessionPlaceholder() {
  const { sessionId } = Route.useParams();
  return (
    <AdminPage title={`Session ${sessionId}`} width="narrow">
      <p className="text-sm text-muted-foreground">
        Session workspace and live transcript arrive in Block 7.
      </p>
    </AdminPage>
  );
}
