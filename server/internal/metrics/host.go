package metrics

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
)

// hostReader turns cumulative CPU time counters into usage between reads.
type hostReader struct {
	dataDir string
	source  string
	prev    []cpu.TimesStat
}

func newHostReader(dataDir string) *hostReader {
	return &hostReader{dataDir: dataDir, source: hostSource()}
}

// hostSource names what the host numbers describe. Inside a container the
// kernel counters belong to the machine running Docker, such as Docker
// Desktop's Linux VM, not to the container.
func hostSource() string {
	name := map[string]string{"darwin": "macOS", "linux": "Linux", "windows": "Windows"}[runtime.GOOS]
	if name == "" {
		name = runtime.GOOS
	}
	if runtime.GOOS == "linux" && inContainer() {
		return "Docker host"
	}
	return name + " host"
}

func inContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	data, err := os.ReadFile("/proc/1/cgroup")
	return err == nil && (strings.Contains(string(data), "docker") || strings.Contains(string(data), "containerd"))
}

var errWarming = errors.New("host CPU counters need a second sample")

func (h *hostReader) read(ctx context.Context) (*Host, error) {
	times, err := cpu.TimesWithContext(ctx, true)
	if err != nil {
		return nil, err
	}
	prev := h.prev
	h.prev = times
	if len(prev) != len(times) || len(times) == 0 {
		return nil, errWarming
	}
	out := &Host{Source: h.source, Cores: make([]float64, len(times))}
	var total, user, system, other, busy float64
	for i, cur := range times {
		d := diffTimes(cur, prev[i])
		t := d.total()
		if t <= 0 {
			continue
		}
		out.Cores[i] = clampPercent(100 * d.busy() / t)
		total += t
		user += d.User + d.Nice
		system += d.System
		other += d.Irq + d.Softirq + d.Steal
		busy += d.busy()
	}
	if total > 0 {
		out.CPU = clampPercent(100 * busy / total)
		out.User = clampPercent(100 * user / total)
		out.System = clampPercent(100 * system / total)
		out.Other = clampPercent(100 * other / total)
	}

	vm, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return nil, err
	}
	out.MemTotal = vm.Total
	if vm.Available <= vm.Total {
		out.MemUsed = vm.Total - vm.Available
	}
	out.MemCache = min(vm.Cached+vm.Buffers, vm.Available)
	if swap, err := mem.SwapMemoryWithContext(ctx); err == nil {
		out.SwapTotal, out.SwapUsed = swap.Total, swap.Used
	}
	if avg, err := load.AvgWithContext(ctx); err == nil {
		out.Load1, out.Load5, out.Load15 = avg.Load1, avg.Load5, avg.Load15
	}
	if h.dataDir != "" {
		if usage, err := disk.UsageWithContext(ctx, h.dataDir); err == nil {
			out.DiskTotal, out.DiskUsed = usage.Total, usage.Used
		}
	}
	return out, nil
}

type cpuDelta struct {
	User, Nice, System, Idle, Iowait, Irq, Softirq, Steal float64
}

func diffTimes(cur, prev cpu.TimesStat) cpuDelta {
	d := func(a, b float64) float64 { return max(0, a-b) }
	return cpuDelta{
		User: d(cur.User, prev.User), Nice: d(cur.Nice, prev.Nice), System: d(cur.System, prev.System),
		Idle: d(cur.Idle, prev.Idle), Iowait: d(cur.Iowait, prev.Iowait), Irq: d(cur.Irq, prev.Irq),
		Softirq: d(cur.Softirq, prev.Softirq), Steal: d(cur.Steal, prev.Steal),
	}
}

// total excludes guest time, which Linux already counts in user time.
func (d cpuDelta) total() float64 {
	return d.User + d.Nice + d.System + d.Idle + d.Iowait + d.Irq + d.Softirq + d.Steal
}

// busy counts I/O wait as idle: the core was free to run other work.
func (d cpuDelta) busy() float64 { return d.total() - d.Idle - d.Iowait }

func clampPercent(v float64) float64 { return min(100, max(0, v)) }
