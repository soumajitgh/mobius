import { createFileRoute } from "@tanstack/react-router";
import { AdminPage } from "@/features/navigation";

export const Route = createFileRoute("/_protected/monitoring")({
  component: MonitoringPlaceholder,
});

function MonitoringPlaceholder() {
  return (
    <AdminPage title="Monitoring" width="wide">
      <p className="text-sm text-muted-foreground">
        Monitoring charts and sandbox telemetry arrive in Block 5.
      </p>
    </AdminPage>
  );
}
