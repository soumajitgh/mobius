import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { Button } from "@/components/ui/button";
import { useAuthStore, useLogoutMutation } from "@/features/auth";
import { AdminPage } from "@/features/navigation";

export const Route = createFileRoute("/_protected/")({
  component: DashboardPlaceholder,
});

function DashboardPlaceholder() {
  const navigate = useNavigate();
  const account = useAuthStore((state) => state.account);
  const logout = useLogoutMutation();

  async function handleLogout() {
    await logout.mutateAsync();
    await navigate({ to: "/signin", replace: true });
  }

  return (
    <AdminPage title="Dashboard" width="default">
      <div className="flex flex-col items-start gap-4 rounded-2xl border border-border bg-card p-6">
        <div className="grid gap-1">
          <h2 className="text-xl font-semibold tracking-tight">
            Welcome back{account?.name ? `, ${account.name.split(" ")[0]}` : ""}
          </h2>
          <p className="text-sm text-muted-foreground">
            Signed in as{" "}
            <span className="font-medium text-foreground">
              {account?.name ?? account?.email}
            </span>
            . Dashboard widgets arrive next in Block 2.
          </p>
        </div>
        <Button
          variant="outline"
          size="sm"
          disabled={logout.isPending}
          onClick={() => void handleLogout()}
        >
          {logout.isPending ? "Signing out…" : "Sign out"}
        </Button>
      </div>
    </AdminPage>
  );
}
