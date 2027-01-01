package sandbox

import (
	"context"

	"github.com/soumajitgh/mobius/apps/server/internal/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox/docker"
)

// Metrics reads resource usage of running session containers for the
// monitoring collector. It only lists and reads; it never changes containers.
func (m *Lifecycle) Metrics() monitoring.Containers { return runtimeMetrics{m.engine} }

type runtimeMetrics struct{ engine *docker.Backend }

func (r runtimeMetrics) Running(ctx context.Context) ([]monitoring.Runtime, error) {
	found, err := r.engine.ListRunning(ctx, map[string]string{docker.ManagedLabel: "true", resourceLabel: "session"})
	if err != nil {
		return nil, err
	}
	out := make([]monitoring.Runtime, 0, len(found))
	for _, c := range found {
		if id := c.Labels[sessionLabel]; id != "" {
			out = append(out, monitoring.Runtime{ProjectID: c.Labels[projectLabel], SessionID: id, ContainerID: c.ID, Status: c.Status})
		}
	}
	return out, nil
}

func (r runtimeMetrics) Stats(ctx context.Context, id string) (monitoring.Counters, error) {
	u, err := r.engine.Stats(ctx, id)
	if err != nil {
		return monitoring.Counters{}, err
	}
	return monitoring.Counters{
		Read: u.Read, CPUNanos: u.CPUNanos, OnlineCPUs: u.OnlineCPUs, MemUsed: u.MemUsed, MemLimit: u.MemLimit,
		PIDs: u.PIDs, PIDLimit: u.PIDLimit, NetRx: u.NetRx, NetTx: u.NetTx, DiskRead: u.DiskRead, DiskWrite: u.DiskWrite,
	}, nil
}
