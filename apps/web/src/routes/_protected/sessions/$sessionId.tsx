import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Navigate } from "@tanstack/react-router";
import { NotFoundPage } from "@/components/route-error";
import { AuthLoading } from "@/features/auth";
import { sessionDetailQueryOptions } from "@/features/sessions";

export const Route = createFileRoute("/_protected/sessions/$sessionId")({
  component: LegacySessionRedirect,
});

function LegacySessionRedirect() {
  const { sessionId } = Route.useParams();
  const query = useQuery(sessionDetailQueryOptions(sessionId));

  if (query.isPending) {
    return <AuthLoading />;
  }

  if (query.data) {
    return (
      <Navigate
        to="/projects/$projectId/sessions/$sessionId"
        params={{ projectId: query.data.project_id, sessionId: query.data.id }}
        replace
      />
    );
  }

  return <NotFoundPage />;
}
