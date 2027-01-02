package task

import (
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
)

func TestTaskCapacity(t *testing.T) {
	now := time.Now()
	s := monitoring.Snapshot{At: now, Host: &monitoring.Host{MemTotal: 16 << 30, MemUsed: 3 << 30, CPU: 20}}
	host := TaskHost{Latest: func() monitoring.Snapshot { return s }, Cores: 8, SandboxCPUs: 2, SandboxBytes: 4 << 30}
	runtime := &testRuntime{}
	m := Service{runtime: runtime}
	load := host.load(now)
	if load.capacity != 3 || m.taskHold(load, "auto", 0, "a") != "" {
		t.Fatalf("capacity %+v", load)
	}
	runtime.active = []string{"a"}
	if m.taskHold(load, "auto", 1, "a") == "" || m.taskHold(load, "one", 1, "b") == "" || m.taskHold(load, "auto", 1, "b") != "" {
		t.Fatal("session isolation or account limit")
	}
	m.lastTaskStart = now
	if m.taskHold(load, "auto", 1, "b") == "" {
		t.Fatal("reused a sample")
	}
	m.lastTaskStart = time.Time{}
	s.Host.MemUsed = 9 << 30
	if m.taskHold(host.load(now), "auto", 1, "b") == "" {
		t.Fatal("overcommitted memory")
	}
	s.Host.MemUsed = 2 << 30
	s.Host.CPU = 90
	if host.load(now).hold == "" {
		t.Fatal("high CPU")
	}
	s.Host.CPU = 10
	if host.load(now.Add(time.Minute)).hold == "" {
		t.Fatal("stale metrics")
	}
	s.DockerErr = true
	if host.load(now).hold == "" {
		t.Fatal("Docker unavailable")
	}
	s.DockerErr = false
	host.SandboxBytes = 0
	if host.load(now).capacity != 1 {
		t.Fatal("uncapped sandbox")
	}
}

type testRuntime struct {
	Runtime
	active []string
}

func (r *testRuntime) Active() []string    { return r.active }
func (r *testRuntime) Busy(id string) bool { return len(r.active) > 0 && id == r.active[0] }
