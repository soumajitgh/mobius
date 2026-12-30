import { createFileRoute } from "@tanstack/react-router";
import { z } from "zod";
import { PublicOnlyRoute, SignInPage } from "@/features/auth";

const signInSearchSchema = z.object({
  redirect: z.string().optional(),
});

export const Route = createFileRoute("/_auth/signin")({
  validateSearch: signInSearchSchema,
  component: SignInRoute,
});

function SignInRoute() {
  const { redirect } = Route.useSearch();
  return (
    <PublicOnlyRoute redirectTo={redirect}>
      <SignInPage redirectTo={redirect} />
    </PublicOnlyRoute>
  );
}
