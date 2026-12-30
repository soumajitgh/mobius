import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Navigate } from "@tanstack/react-router";
import { useAuthStore } from "../auth-store";
import { accountQueryOptions, onboardingStatusQueryOptions } from "../queries";
import { isSafeRedirect } from "../schemas";
import { AuthLoading } from "./auth-loading";

interface PublicOnlyRouteProps {
  children: ReactNode;
  redirectTo?: string;
}

export function PublicOnlyRoute({
  children,
  redirectTo,
}: PublicOnlyRouteProps) {
  const accessToken = useAuthStore((state) => state.accessToken);
  const onboardingQuery = useQuery(onboardingStatusQueryOptions());
  const accountQuery = useQuery(accountQueryOptions(Boolean(accessToken)));

  if (onboardingQuery.isPending) {
    return <AuthLoading />;
  }

  if (onboardingQuery.data && !onboardingQuery.data.initialized) {
    return <Navigate to="/onboarding" replace />;
  }

  if (accessToken && accountQuery.isPending) {
    return <AuthLoading />;
  }

  if (accessToken && accountQuery.data) {
    return <Navigate to={isSafeRedirect(redirectTo)} replace />;
  }

  return children;
}

interface OnboardingGuardProps {
  children: ReactNode;
}

export function OnboardingGuard({ children }: OnboardingGuardProps) {
  const accessToken = useAuthStore((state) => state.accessToken);
  const onboardingQuery = useQuery(onboardingStatusQueryOptions());
  const accountQuery = useQuery(accountQueryOptions(Boolean(accessToken)));

  if (onboardingQuery.isPending) {
    return <AuthLoading />;
  }

  if (onboardingQuery.data?.initialized) {
    if (accessToken && accountQuery.isPending) {
      return <AuthLoading />;
    }
    return <Navigate to={accountQuery.data ? "/" : "/signin"} replace />;
  }

  return children;
}
