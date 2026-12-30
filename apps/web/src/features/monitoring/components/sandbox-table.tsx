import type { MonitoringSummary } from "@mobius/api";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";

type MonitoringSandbox = MonitoringSummary["sandboxes"][number];
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  formatBytes,
  formatNumber,
  formatPercent,
  formatRate,
  meterLevel,
  seriesColor,
} from "../format";

interface SandboxTableProps {
  sandboxes: MonitoringSandbox[];
}

export function SandboxTable({ sandboxes }: SandboxTableProps) {
  return (
    <section
      aria-labelledby="sandboxes-table-title"
      className="grid min-w-0 gap-3 rounded-2xl border border-border bg-card p-5"
    >
      <div className="flex items-center justify-between gap-2">
        <h3
          id="sandboxes-table-title"
          className="text-base font-semibold tracking-tight"
        >
          Sandboxes
        </h3>
        <span className="text-xs text-muted-foreground tabular-nums">
          {sandboxes.length} total
        </span>
      </div>

      {sandboxes.length === 0 ? (
        <p className="py-6 text-center text-sm text-muted-foreground">
          No session sandboxes exist yet.
        </p>
      ) : (
        <div className="overflow-x-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Session</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>CPU</TableHead>
                <TableHead>Memory</TableHead>
                <TableHead>PIDs</TableHead>
                <TableHead>Network</TableHead>
                <TableHead>Disk I/O</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {sandboxes.map((sb) => {
                const memPct = formatPercent(
                  sb.mem_used_bytes,
                  sb.mem_limit_bytes,
                );
                const memLevel = meterLevel(memPct);

                return (
                  <TableRow key={sb.session_id}>
                    <TableCell className="max-w-56">
                      <div className="flex min-w-0 items-center gap-2.5">
                        <span
                          aria-hidden="true"
                          className="size-2 shrink-0 rounded-full"
                          style={{ background: seriesColor(sb.slot) }}
                        />
                        <div className="min-w-0">
                          {sb.project_id ? (
                            <Link
                              to="/projects/$projectId/sessions/$sessionId"
                              params={{
                                projectId: sb.project_id,
                                sessionId: sb.session_id,
                              }}
                              className="block truncate font-medium text-foreground hover:text-primary"
                            >
                              {sb.name}
                            </Link>
                          ) : (
                            <span className="block truncate font-medium text-muted-foreground">
                              {sb.name}
                            </span>
                          )}
                          {sb.project_name ? (
                            <span className="block truncate text-xs text-muted-foreground">
                              {sb.project_name}
                            </span>
                          ) : null}
                        </div>
                      </div>
                    </TableCell>

                    <TableCell>
                      <div className="flex items-center gap-1.5 text-xs">
                        <span
                          aria-hidden="true"
                          className={cn(
                            "size-1.5 rounded-full",
                            sb.running
                              ? "bg-status-ready"
                              : "bg-muted-foreground/60",
                          )}
                        />
                        <span>{sb.running ? "Running" : "Stopped"}</span>
                      </div>
                      {sb.running && sb.status ? (
                        <span className="block text-[0.7rem] text-muted-foreground">
                          {sb.status}
                        </span>
                      ) : null}
                    </TableCell>

                    <TableCell className="tabular-nums">
                      {!sb.running ? (
                        <span className="text-muted-foreground">—</span>
                      ) : sb.warm ? (
                        <div>
                          <span className="font-medium">
                            {formatNumber(sb.cpu_percent)}%
                          </span>
                          <span className="block text-xs text-muted-foreground">
                            {formatNumber(sb.cores)} of{" "}
                            {formatNumber(sb.cpu_limit)} cores
                          </span>
                        </div>
                      ) : (
                        <span className="text-xs text-muted-foreground">
                          Measuring
                        </span>
                      )}
                    </TableCell>

                    <TableCell className="tabular-nums">
                      {!sb.running ? (
                        <span className="text-muted-foreground">—</span>
                      ) : (
                        <div>
                          <span
                            className={cn(
                              "font-medium",
                              memLevel === "critical" && "text-destructive",
                              memLevel === "warning" && "text-level-warning",
                            )}
                          >
                            {formatBytes(sb.mem_used_bytes)}
                          </span>
                          {sb.mem_limit_bytes > 0 ? (
                            <span className="block text-xs text-muted-foreground">
                              of {formatBytes(sb.mem_limit_bytes)}
                            </span>
                          ) : null}
                        </div>
                      )}
                    </TableCell>

                    <TableCell className="text-xs tabular-nums">
                      {!sb.running ? (
                        <span className="text-muted-foreground">—</span>
                      ) : sb.pid_limit > 0 ? (
                        `${sb.pids} / ${sb.pid_limit}`
                      ) : (
                        String(sb.pids)
                      )}
                    </TableCell>

                    <TableCell className="text-xs text-muted-foreground tabular-nums">
                      {!sb.running ? (
                        "—"
                      ) : (
                        <div>
                          <div>↓ {formatRate(sb.net_rx_bytes_per_sec)}</div>
                          <div>↑ {formatRate(sb.net_tx_bytes_per_sec)}</div>
                        </div>
                      )}
                    </TableCell>

                    <TableCell className="text-xs text-muted-foreground tabular-nums">
                      {!sb.running ? (
                        "—"
                      ) : (
                        <div>
                          <div>R {formatRate(sb.disk_read_bytes_per_sec)}</div>
                          <div>W {formatRate(sb.disk_write_bytes_per_sec)}</div>
                        </div>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </section>
  );
}
