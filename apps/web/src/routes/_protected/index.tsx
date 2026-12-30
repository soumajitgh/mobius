import { createFileRoute } from "@tanstack/react-router";
import {
  DashboardPage,
  type DashboardStatusFilter,
} from "@/features/dashboard";

export interface DashboardSearch {
  status?: Exclude<DashboardStatusFilter, "">;
  page?: number;
}

export const Route = createFileRoute("/_protected/")({
  validateSearch: (search: Record<string, unknown>): DashboardSearch => {
    const rawStatus = search.status;
    const status =
      rawStatus === "running" ||
      rawStatus === "starting" ||
      rawStatus === "idle" ||
      rawStatus === "failed"
        ? rawStatus
        : undefined;
    const rawPage = Number(search.page);
    const page = Number.isInteger(rawPage) && rawPage > 1 ? rawPage : undefined;
    return { status, page };
  },
  component: DashboardRouteComponent,
});

function DashboardRouteComponent() {
  const { status, page } = Route.useSearch();
  return <DashboardPage status={status ?? ""} page={page ?? 1} />;
}
