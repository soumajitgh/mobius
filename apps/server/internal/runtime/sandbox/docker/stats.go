package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Running is a running container found by label.
type Running struct {
	ID     string
	Labels map[string]string
	// Status is Docker's human-readable state, such as "Up 3 hours".
	Status string
}

// ListRunning lists running containers with the given label values. Unlike
// Find it does not inspect each container, so it is cheap to call often.
func (b *Backend) ListRunning(ctx context.Context, labels map[string]string) ([]Running, error) {
	filters := make(client.Filters)
	for key, value := range labels {
		filters.Add("label", key+"="+value)
	}
	filters.Add("status", "running")
	list, err := b.client.ContainerList(ctx, client.ContainerListOptions{Filters: filters})
	if err != nil {
		return nil, err
	}
	out := make([]Running, 0, len(list.Items))
	for _, c := range list.Items {
		if c.Labels[ManagedLabel] == "true" && containerID.MatchString(c.ID) {
			out = append(out, Running{ID: c.ID, Labels: c.Labels, Status: c.Status})
		}
	}
	return out, nil
}

// Usage is one read of a container's cumulative resource counters.
type Usage struct {
	Read       time.Time
	CPUNanos   uint64
	OnlineCPUs uint32
	// MemUsed excludes inactive file cache, matching docker stats.
	MemUsed   uint64
	MemLimit  uint64
	PIDs      uint64
	PIDLimit  uint64
	NetRx     uint64
	NetTx     uint64
	DiskRead  uint64
	DiskWrite uint64
}

// Stats reads a container's counters once, without waiting for a second
// sample. Callers compute rates from consecutive reads.
func (b *Backend) Stats(ctx context.Context, id string) (Usage, error) {
	if !containerID.MatchString(id) {
		return Usage{}, fmt.Errorf("invalid container ID %q", id)
	}
	result, err := b.client.ContainerStats(ctx, id, client.ContainerStatsOptions{})
	if err != nil {
		return Usage{}, err
	}
	defer result.Body.Close()
	var stats container.StatsResponse
	if err := json.NewDecoder(io.LimitReader(result.Body, 1<<20)).Decode(&stats); err != nil {
		return Usage{}, fmt.Errorf("decode container stats: %w", err)
	}
	return usage(stats), nil
}

func usage(s container.StatsResponse) Usage {
	u := Usage{
		Read: s.Read, CPUNanos: s.CPUStats.CPUUsage.TotalUsage, OnlineCPUs: s.CPUStats.OnlineCPUs,
		MemUsed: s.MemoryStats.Usage, MemLimit: s.MemoryStats.Limit, PIDs: s.PidsStats.Current,
	}
	// cgroup v2 reports inactive_file; v1 reports total_inactive_file.
	inactive, ok := s.MemoryStats.Stats["inactive_file"]
	if !ok {
		inactive = s.MemoryStats.Stats["total_inactive_file"]
	}
	if inactive < u.MemUsed {
		u.MemUsed -= inactive
	}
	// An unlimited PID cgroup reports the maximum value.
	if s.PidsStats.Limit < math.MaxUint32 {
		u.PIDLimit = s.PidsStats.Limit
	}
	for _, n := range s.Networks {
		u.NetRx += n.RxBytes
		u.NetTx += n.TxBytes
	}
	for _, e := range s.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(e.Op) {
		case "read":
			u.DiskRead += e.Value
		case "write":
			u.DiskWrite += e.Value
		}
	}
	return u
}
