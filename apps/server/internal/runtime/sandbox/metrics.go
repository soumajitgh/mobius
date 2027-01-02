package sandbox

import (
	"context"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox/docker"
)

// ContainerRuntime describes one running session container.
type ContainerRuntime struct {
	ProjectID   string
	SessionID   string
	ContainerID string
	Status      string
}

// ContainerCounters is one sample of container resource counters.
type ContainerCounters struct {
	Read       time.Time
	CPUNanos   uint64
	OnlineCPUs uint32
	MemUsed    uint64
	MemLimit   uint64
	PIDs       uint64
	PIDLimit   uint64
	NetRx      uint64
	NetTx      uint64
	DiskRead   uint64
	DiskWrite  uint64
}

// ContainerMetrics reads running session containers and their counters.
type ContainerMetrics interface {
	Running(ctx context.Context) ([]ContainerRuntime, error)
	Stats(ctx context.Context, id string) (ContainerCounters, error)
}

// Metrics reads resource usage of running session containers. It only lists and
// reads; it never changes containers.
func (m *Lifecycle) Metrics() ContainerMetrics { return runtimeMetrics{m.engine} }

type runtimeMetrics struct{ engine *docker.Backend }

func (r runtimeMetrics) Running(ctx context.Context) ([]ContainerRuntime, error) {
	found, err := r.engine.ListRunning(ctx, map[string]string{docker.ManagedLabel: "true", resourceLabel: "session"})
	if err != nil {
		return nil, err
	}
	out := make([]ContainerRuntime, 0, len(found))
	for _, c := range found {
		if id := c.Labels[sessionLabel]; id != "" {
			out = append(out, ContainerRuntime{ProjectID: c.Labels[projectLabel], SessionID: id, ContainerID: c.ID, Status: c.Status})
		}
	}
	return out, nil
}

func (r runtimeMetrics) Stats(ctx context.Context, id string) (ContainerCounters, error) {
	u, err := r.engine.Stats(ctx, id)
	if err != nil {
		return ContainerCounters{}, err
	}
	return ContainerCounters{
		Read: u.Read, CPUNanos: u.CPUNanos, OnlineCPUs: u.OnlineCPUs, MemUsed: u.MemUsed, MemLimit: u.MemLimit,
		PIDs: u.PIDs, PIDLimit: u.PIDLimit, NetRx: u.NetRx, NetTx: u.NetTx, DiskRead: u.DiskRead, DiskWrite: u.DiskWrite,
	}, nil
}
