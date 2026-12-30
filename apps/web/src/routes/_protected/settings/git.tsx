import { createFileRoute } from "@tanstack/react-router";
import { AdminPage } from "@/features/navigation";

export const Route = createFileRoute("/_protected/settings/git")({
  component: GitSettingsPlaceholder,
});

function GitSettingsPlaceholder() {
  return (
    <AdminPage title="Git providers" width="narrow">
      <p className="text-sm text-muted-foreground">
        Git provider connections arrive in Block 3.
      </p>
    </AdminPage>
  );
}
