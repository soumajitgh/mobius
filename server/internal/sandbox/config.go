package sandbox

import (
	"errors"
	"math"
)

const BaseImageTag = "mobius/base:v1"

type Limits struct {
	CPUs        float64 `json:"cpus"`
	MemoryBytes int64   `json:"memory_bytes"`
	PIDs        int64   `json:"pids"`
}

func DefaultLimits() Limits {
	return Limits{CPUs: 2, MemoryBytes: 2 << 30, PIDs: 512}
}

func (l Limits) Validate() error {
	nanoCPUs := math.Round(l.CPUs * 1e9)
	if !(nanoCPUs >= 1 && nanoCPUs < float64(math.MaxInt64)) || l.MemoryBytes < 6<<20 || l.PIDs < 1 {
		return errors.New("sandbox limits require a positive CPU and PID limit and at least 6 MiB of memory")
	}
	return nil
}
