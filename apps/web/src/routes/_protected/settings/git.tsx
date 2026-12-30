import { createFileRoute } from "@tanstack/react-router";
import { GitProvidersPage } from "@/features/connections";

export const Route = createFileRoute("/_protected/settings/git")({
  component: GitProvidersPage,
});
