import { createFileRoute } from "@tanstack/react-router";
import { SessionDetailPage } from "@/features/sessions";

export const Route = createFileRoute(
  "/_protected/projects/$projectId/sessions/$sessionId",
)({
  component: SessionDetailRouteComponent,
});

function SessionDetailRouteComponent() {
  const { projectId, sessionId } = Route.useParams();
  return <SessionDetailPage projectId={projectId} sessionId={sessionId} />;
}
