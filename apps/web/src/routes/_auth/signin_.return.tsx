import { createFileRoute } from "@tanstack/react-router";
import { SignInReturnPage } from "@/features/connections";

// ChatGPT's sign-in ends here. The page needs no session.
export const Route = createFileRoute("/_auth/signin_/return")({
  component: SignInReturnPage,
});
