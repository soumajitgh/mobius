import type { DeviceFilter } from "@mobius/api";
import { createFileRoute } from "@tanstack/react-router";
import { DevicesPage } from "@/features/devices";

export interface DevicesSearch {
  filter?: DeviceFilter;
}

export const Route = createFileRoute("/_protected/devices")({
  validateSearch: (search: Record<string, unknown>): DevicesSearch => ({
    filter:
      search.filter === "mobile" ||
      search.filter === "web" ||
      search.filter === "api" ||
      search.filter === "all"
        ? search.filter
        : undefined,
  }),
  component: DevicesRouteComponent,
});

function DevicesRouteComponent() {
  const { filter } = Route.useSearch();
  return <DevicesPage filter={filter ?? "all"} />;
}
