# Monitoring

The **Monitoring** page at `/web/` shows CPU and memory use of the host and of each running project sandbox, live and for up to seven days.

## What the page shows

- **Figures:** host CPU with a bar per core, host memory, running sandboxes, and free space on the disk that holds the project workspaces. A figure is flagged **High** at 80% and **Critical** at 95%.
- **Host charts:** CPU split into user, system, and interrupt and steal time, and memory split into memory in use and reclaimable cache. A series the operating system does not report, such as cache on macOS, is left out.
- **Sandbox charts:** each sandbox's CPU as a share of its CPU limit and its memory use against its memory limit. Markers show when a sandbox started or stopped.
- **Sandbox table:** status, CPU, memory, process count, and network and disk rates for every project sandbox. Running sandboxes come first.

Each project keeps the same chart color everywhere, in creation order. Projects past the eighth share a neutral color.

## Time ranges

| Range | Resolution | Refreshes every |
|---|---|---|
| 15m (live) | each sample | 2 s |
| 1h | 15 s averages | 15 s |
| 6h, 24h | 1 min averages | 1 min |
| 7d | 5 min averages | 5 min |

Ranges longer than 15 minutes also draw a dashed **Peak** line, the highest CPU sample in each bucket, so short spikes are not averaged away. A gap in a line means no sample was taken, for example while the server was stopped.

The page polls only while its tab is visible. **Pause** stops updates.

## How values are measured

- **Host CPU** is the share of time that cores were not idle or waiting for I/O, measured between consecutive samples.
- **Host memory in use** is total memory minus memory the kernel reports as available, so page cache does not count as used.
- **Sandbox CPU** comes from the container's cumulative CPU time divided by the time between two Docker stats reads, which matches `docker stats`. It is shown against the sandbox CPU limit (`MOBIUS_SANDBOX_LIMITS`), so 100% means the sandbox is using its whole allowance.
- **Sandbox memory** is the container's memory use minus inactive file cache, which also matches `docker stats`.

When Mobius runs in a container, as with `make dev-compose`, the host figures describe the machine that runs Docker, such as the Docker Desktop VM, and the page labels the source **Docker host**.

## Sampling and storage

The server samples every 2 seconds while someone has the page open and every 10 seconds otherwise. It only reads kernel counters and the Docker stats API; it never runs commands in a sandbox.

Recent samples stay in memory. One-minute averages and peaks are saved to the `metric_rollups` table in SQLite, so the 6h, 24h and 7d ranges survive a restart. Rows older than seven days are deleted every hour.
