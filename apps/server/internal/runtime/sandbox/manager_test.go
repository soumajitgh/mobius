package sandbox_test

import (
	"math"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
)

func TestNewRequiresStore(t *testing.T) {
	if _, err := sandbox.New(nil, nil, nil, sandbox.DefaultLimits(), nil); err == nil {
		t.Fatal("New(nil store) succeeded, want error")
	}
}

func TestLimitsValidate(t *testing.T) {
	for _, l := range []sandbox.Limits{sandbox.DefaultLimits(), {PIDs: 1}, {CPUs: 0.5, PIDs: 1}, {MemoryBytes: 6 << 20, PIDs: 1}} {
		if err := l.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v", l, err)
		}
	}
	for _, l := range []sandbox.Limits{
		{CPUs: -1, PIDs: 1}, {CPUs: math.NaN(), PIDs: 1}, {CPUs: math.Inf(1), PIDs: 1}, {CPUs: 1e-12, PIDs: 1},
		{MemoryBytes: -1, PIDs: 1}, {MemoryBytes: 1 << 20, PIDs: 1}, {CPUs: 1, MemoryBytes: 1 << 30},
	} {
		if err := l.Validate(); err == nil {
			t.Errorf("Validate(%+v) accepted invalid limits", l)
		}
	}
}
