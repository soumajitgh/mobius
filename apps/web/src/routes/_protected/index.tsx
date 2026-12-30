import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { Button } from "@/components/ui/button";
import { useAuthStore, useLogoutMutation } from "@/features/auth";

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
    <main className="flex min-h-dvh flex-col items-center justify-center gap-4 p-6 text-center">
      <h1 className="text-3xl leading-none font-extrabold tracking-[-0.048em]">
        mobius
      </h1>
      <p className="text-sm text-muted-foreground">
        Signed in as{" "}
        <span className="font-medium text-foreground">
          {account?.name ?? account?.email}
        </span>
      </p>
      <Button
        variant="outline"
        size="sm"
        disabled={logout.isPending}
        onClick={() => void handleLogout()}
      >
        {logout.isPending ? "Signing out…" : "Sign out"}
      </Button>
    </main>
  );
}
