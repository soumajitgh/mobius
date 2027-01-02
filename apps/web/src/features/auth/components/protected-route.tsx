import { memo, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Navigate, Outlet, useRouter } from "@tanstack/react-router";
import { Button } from "@/components/ui/button";
import { api, isApiError } from "@/lib/api-client";
import { useAuthStore } from "../auth-store";
import {
  accountQueryOptions,
  onboardingStatusQueryOptions,
  useLogoutMutation,
} from "../queries";
import type { AccountRole } from "../types";
import { AuthLoading } from "./auth-loading";

interface ProtectedRouteProps {
  children?: ReactNode;
  requiredRole?: AccountRole;
  requireCompletedOnboarding?: boolean;
}

// Navigate runs again whenever it renders with new props. Reading the location once,
// without subscribing to it, keeps the redirect from triggering itself.
const RedirectToSignIn = memo(function RedirectToSignIn() {
  const router = useRouter();
  const [redirect] = useState(() => router.state.location.href);
  return (
    <Navigate
      to="/signin"
      search={redirect && redirect !== "/" ? { redirect } : {}}
      replace
    />
  );
});

export function ProtectedRoute({
  children,
  requiredRole = "admin",
  requireCompletedOnboarding = true,
}: ProtectedRouteProps) {
  const accessToken = useAuthStore((state) => state.accessToken);
  const cachedAccount = useAuthStore((state) => state.account);
  const logout = useLogoutMutation();

  const onboardingQuery = useQuery(onboardingStatusQueryOptions());
  const accountQuery = useQuery(accountQueryOptions(Boolean(accessToken)));
  const onboardingStateQuery = useQuery({
    queryKey: ["onboarding", "state"],
    queryFn: ({ signal }) => api.account.getOnboarding({ signal }),
    enabled: Boolean(accessToken) && requireCompletedOnboarding,
    staleTime: 10_000,
  });

  if (onboardingQuery.isPending && !accessToken) {
    return <AuthLoading />;
  }

  if (onboardingQuery.data && !onboardingQuery.data.initialized) {
    return <Navigate to="/onboarding" replace />;
  }

  if (!accessToken) {
    return <RedirectToSignIn />;
  }

  const account = accountQuery.data ?? cachedAccount;

  if (accountQuery.isPending && !account) {
    return <AuthLoading />;
  }

  if (accountQuery.isError) {
    const status = isApiError(accountQuery.error)
      ? accountQuery.error.status
      : undefined;

    if (status === 401 || status === 403) {
      return <RedirectToSignIn />;
    }

    if (!account) {
      return (
        <main className="flex min-h-dvh flex-col items-center justify-center gap-4 p-6 text-center">
          <div className="grid max-w-sm gap-1.5">
            <h1 className="text-lg font-semibold tracking-tight">
              Cannot reach the Mobius server
            </h1>
            <p className="text-sm text-muted-foreground">
              Check that your server is running and try again.
            </p>
          </div>
          <Button
            variant="outline"
            size="sm"
            onClick={() => void accountQuery.refetch()}
          >
            Retry
          </Button>
        </main>
      );
    }
  }

  if (!account) {
    return <AuthLoading />;
  }

  if (requiredRole && account.role !== requiredRole) {
    return (
      <main className="flex min-h-dvh flex-col items-center justify-center gap-4 p-6 text-center">
        <div className="grid max-w-sm gap-1.5">
          <h1 className="text-lg font-semibold tracking-tight">
            Admin access required
          </h1>
          <p className="text-sm text-muted-foreground">
            Your account does not have permission to open the web dashboard.
          </p>
        </div>
        <Button
          variant="outline"
          size="sm"
          disabled={logout.isPending}
          onClick={() => logout.mutate()}
        >
          Sign out
        </Button>
      </main>
    );
  }

  if (requireCompletedOnboarding) {
    if (onboardingStateQuery.isPending) {
      return <AuthLoading />;
    }
    const state = onboardingStateQuery.data;
    if (state && !state.completed) {
      return (
        <Navigate
          to={
            state.current_step === "llm" ? "/onboarding/llm" : "/onboarding/git"
          }
          replace
        />
      );
    }
  }

  return children ?? <Outlet />;
}
