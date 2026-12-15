package session

import (
	"math"
	"time"

	"github.com/soumajitgh/mobius/server/internal/metrics"
)

// TaskHost supplies the same host samples and sandbox limits as Monitoring.
// Cores is the CPU budget visible to the server.
type TaskHost struct {
	Latest       func() metrics.Snapshot
	Cores        int
	SandboxCPUs  float64
	SandboxBytes int64
}

type taskLoad struct {
	capacity int
	hold     string
	sampled  time.Time
	memory   uint64
	free     uint64
	usage    map[string]uint64
}

func (h *TaskHost) load(now time.Time) taskLoad {
	if h == nil {
		return taskLoad{hold: "Scheduler unavailable"}
	}
	s := h.Latest()
	host := s.Host
	if s.DockerErr {
		return taskLoad{hold: "Waiting for Docker"}
	}
	if host == nil || host.MemTotal == 0 || host.MemUsed > host.MemTotal || now.Sub(s.At) > 25*time.Second || s.At.After(now) || math.IsNaN(host.CPU) {
		return taskLoad{hold: "Waiting for host metrics"}
	}
	// Leave at least 15% of RAM and 20% of CPU for the host. On small
	// machines admit at most one task if its sandbox cap exceeds that budget.
	reserve := max(uint64(512<<20), host.MemTotal*15/100)
	if host.MemTotal <= reserve {
		return taskLoad{hold: "Insufficient host memory"}
	}
	budget := host.MemTotal - reserve
	mem := uint64(h.SandboxBytes)
	if mem == 0 || mem > budget {
		mem = budget
	}
	cpuSlots := 1
	if h.SandboxCPUs > 0 {
		cpuSlots = max(1, int(float64(h.Cores)*0.8/h.SandboxCPUs))
	}
	l := taskLoad{capacity: min(8, cpuSlots, int(budget/mem)), sampled: s.At,
		memory: mem, free: budget - min(budget, host.MemUsed), usage: map[string]uint64{}}
	for _, box := range s.Sandboxes {
		l.usage[box.SessionID] = box.MemUsed
	}
	switch {
	case host.CPU >= 80 || host.Load1 > float64(h.Cores):
		l.hold = "High CPU load"
	case host.MemUsed >= budget:
		l.hold = "Low available memory"
	case host.DiskTotal != 0 && host.DiskUsed >= host.DiskTotal-host.DiskTotal/20:
		l.hold = "Low disk space"
	}
	return l
}

var taskModes = map[string]int{"auto": 8, "one": 1, "two": 2, "four": 4, "paused": 0}

// Call under m.mu. Reserve the unused part of each active sandbox's budget,
// since measured usage can lag behind a recently launched process.
func (m *Manager) taskHold(l taskLoad, mode string, running int, target string) string {
	if mode == "paused" {
		return "Queue paused"
	}
	if l.hold != "" {
		return l.hold
	}
	if running >= taskModes[mode] || len(m.turns)+len(m.starts) >= l.capacity {
		return "At capacity"
	}
	if !l.sampled.After(m.lastTaskStart) {
		return "Waiting for fresh metrics"
	}
	if target != "" && m.busy(target) {
		return "Session busy"
	}
	free := l.free
	for id := range m.turns {
		free -= min(free, l.memory-min(l.memory, l.usage[id]))
	}
	for id := range m.starts {
		free -= min(free, l.memory-min(l.memory, l.usage[id]))
	}
	if free < l.memory-min(l.memory, l.usage[target]) {
		// A sandbox limit can be larger than the whole machine. Permit a
		// single turn only when at least half the usable budget is still free.
		if l.capacity != 1 || free < l.memory/2 {
			return "Low available memory"
		}
	}
	return ""
}
