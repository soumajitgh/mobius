import { createFileRoute } from "@tanstack/react-router";
import { AdminPage } from "@/features/navigation";

export const Route = createFileRoute("/_protected/settings/")({
  component: SettingsPlaceholder,
});

function SettingsPlaceholder() {
  return (
    <AdminPage title="Settings" width="narrow">
      <p className="text-sm text-muted-foreground">
        Account, Git, and LLM settings arrive in Block 3.
      </p>
    </AdminPage>
  );
}
