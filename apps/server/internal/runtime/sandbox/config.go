package sandbox

import (
	"errors"
	"math"
)

const BaseImageTag = "mobius/base:v1"

// Limits are the resource caps of every session container. A CPUs or
// MemoryBytes of 0 leaves that resource uncapped; the PID cap is required.
type Limits struct {
	CPUs        float64 `json:"cpus"`
	MemoryBytes int64   `json:"memory_bytes"`
	PIDs        int64   `json:"pids"`
}

// DefaultLimits returns the caps OpenHands gives its conversation containers:
// 2 CPUs, 4 GiB of memory and 512 processes.
func DefaultLimits() Limits {
	return Limits{CPUs: 2, MemoryBytes: 4 << 30, PIDs: 512}
}

func (l Limits) Validate() error {
	nanoCPUs := math.Round(l.CPUs * 1e9)
	cpusOK := l.CPUs == 0 || (nanoCPUs >= 1 && nanoCPUs < float64(math.MaxInt64))
	memoryOK := l.MemoryBytes == 0 || l.MemoryBytes >= 6<<20
	if !cpusOK || !memoryOK || l.PIDs < 1 {
		return errors.New("sandbox limits require a positive PID limit, a CPU limit that is 0 (uncapped) or positive, and a memory limit that is 0 (uncapped) or at least 6 MiB")
	}
	return nil
}
