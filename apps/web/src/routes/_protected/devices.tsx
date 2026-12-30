import { createFileRoute } from "@tanstack/react-router";
import { AdminPage } from "@/features/navigation";

export const Route = createFileRoute("/_protected/devices")({
  component: DevicesPlaceholder,
});

function DevicesPlaceholder() {
  return (
    <AdminPage title="Connections" width="wide">
      <p className="text-sm text-muted-foreground">
        Connected devices and pairing arrive in Block 2.
      </p>
    </AdminPage>
  );
}
