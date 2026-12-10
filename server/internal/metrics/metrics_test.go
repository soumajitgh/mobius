package metrics

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/migrations"
)

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func TestTierBucketsKeepAverageAndPeak(t *testing.T) {
	tr := newTier(time.Minute, 4)
	base := int64(10 * 60_000)
	for i, v := range []float64{10, 90, 20} {
		if _, closed := tr.add(base+int64(i)*20_000, v, v, 1); closed {
			t.Fatalf("sample %d closed the open bucket", i)
		}
	}
	closed, ok := tr.add(base+60_000, 5, 5, 1)
	if !ok || closed.T != base || closed.N != 3 {
		t.Fatalf("closed bucket = %+v, %v", closed, ok)
	}
	near(t, "avg", closed.Avg, 40)
	near(t, "max", closed.Max, 90)
	points := tr.since(0)
	if len(points) != 2 || points[1].T != base+60_000 || points[1].Avg != 5 {
		t.Fatalf("since = %+v", points)
	}
	if _, ok := tr.add(base, 1, 1, 1); ok || len(tr.since(0)) != 2 {
		t.Fatal("a sample older than the open bucket changed history")
	}
}

func TestRawTierWrapsInTimeOrder(t *testing.T) {
	tr := newTier(0, 3)
	for i := range 5 {
		tr.add(int64(i), float64(i), float64(i), 1)
	}
	points := tr.since(0)
	if len(points) != 3 || points[0].T != 2 || points[2].T != 4 {
		t.Fatalf("since = %+v", points)
	}
	if got := tr.since(4); len(got) != 1 || got[0].T != 4 {
		t.Fatalf("since(4) = %+v", got)
	}
}

func TestAlignLeavesGaps(t *testing.T) {
	table := align(map[string][]Point{
		"a": {{T: 1, Avg: 1, Max: 1}, {T: 3, Avg: 3, Max: 3}},
		"b": {{T: 2, Avg: 2, Max: 2}},
	})
	if len(table.Times) != 3 || table.Avg["a"][1] != nil || *table.Avg["b"][1] != 2 || table.Avg["b"][0] != nil {
		t.Fatalf("table = %+v", table)
	}
}

func TestCPUDeltaCountsIOWaitAsIdle(t *testing.T) {
	prev := cpu.TimesStat{User: 10, System: 5, Idle: 80, Iowait: 5}
	cur := cpu.TimesStat{User: 30, System: 10, Idle: 120, Iowait: 15, Steal: 5}
	d := diffTimes(cur, prev)
	near(t, "total", d.total(), 80)
	near(t, "busy", d.busy(), 30)
}

func TestRates(t *testing.T) {
	rt := Runtime{ProjectID: "p", ContainerID: "c"}
	at := time.Unix(100, 0)
	prev := Counters{Read: at, CPUNanos: 1e9, NetRx: 1000, DiskWrite: 0}
	cur := Counters{Read: at.Add(2 * time.Second), CPUNanos: 3e9, NetRx: 5000, DiskWrite: 4096, MemUsed: 64, MemLimit: 128}

	cold := rates(rt, cur, nil, 2)
	if cold.Warm || cold.MemUsed != 64 {
		t.Fatalf("first sample = %+v", cold)
	}
	s := rates(rt, cur, &prev, 2)
	if !s.Warm {
		t.Fatal("sample with a previous read is cold")
	}
	near(t, "cores", s.Cores, 1)
	near(t, "cpu", s.CPU, 50)
	near(t, "rx", s.NetRx, 2000)
	near(t, "write", s.DiskWrite, 2048)

	restarted := cur
	restarted.CPUNanos = 1
	if rates(rt, restarted, &prev, 2).Warm {
		t.Fatal("a counter reset produced a rate")
	}
	if got := rates(rt, cur, &prev, 0).CPULimit; got != 0 {
		t.Fatalf("without a limit or online CPUs the limit = %v", got)
	}
}

type fakeContainers struct {
	mu       sync.Mutex
	running  []Runtime
	counters map[string]Counters
	err      error
}

func (f *fakeContainers) Running(context.Context) ([]Runtime, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Runtime(nil), f.running...), f.err
}

func (f *fakeContainers) Stats(_ context.Context, id string) (Counters, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.counters[id]
	if !ok {
		return Counters{}, errors.New("gone")
	}
	return c, nil
}

func TestCollectorRecordsSandboxesAndEvents(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	clock := func() time.Time { return now }
	read := now
	fake := &fakeContainers{
		running:  []Runtime{{ProjectID: "p1", SessionID: "s1", ContainerID: "c1", Status: "Up 2 minutes"}},
		counters: map[string]Counters{"c1": {Read: read, CPUNanos: 0, MemUsed: 100, MemLimit: 1000}},
	}
	c := New(Options{Containers: fake, CPULimit: 2, Clock: clock})
	c.readHost = func(context.Context) (*Host, error) { return nil, errWarming }
	ctx := t.Context()

	c.tick(ctx)
	if snap := c.Latest(); len(snap.Sandboxes) != 1 || snap.Sandboxes[0].Warm {
		t.Fatalf("first snapshot = %+v", snap)
	}

	now = now.Add(2 * time.Second)
	fake.counters["c1"] = Counters{Read: read.Add(2 * time.Second), CPUNanos: 2e9, MemUsed: 300, MemLimit: 1000}
	c.tick(ctx)
	snap := c.Latest()
	if len(snap.Sandboxes) != 1 || !snap.Sandboxes[0].Warm {
		t.Fatalf("second snapshot = %+v", snap)
	}
	near(t, "cpu", snap.Sandboxes[0].CPU, 50)

	now = now.Add(2 * time.Second)
	fake.running = nil
	c.tick(ctx)

	series := c.Query(LookupRange("15m"), 0)
	if len(series.Sandboxes) != 1 || series.Sandboxes[0] != "s1" || series.MemLimits["s1"] != 1000 {
		t.Fatalf("sandboxes = %v, limits = %v", series.Sandboxes, series.MemLimits)
	}
	mem := series.Table.Avg[SandboxMem("s1")]
	cpuSeries := series.Table.Avg[SandboxCPU("s1")]
	if len(mem) != 2 || *mem[0] != 100 || *mem[1] != 300 || cpuSeries[0] != nil || *cpuSeries[1] != 50 {
		t.Fatalf("memory %v, cpu %v", mem, cpuSeries)
	}
	if len(series.Events) != 1 || series.Events[0].Kind != EventStopped {
		t.Fatalf("events = %+v", series.Events)
	}

	after := c.Query(LookupRange("15m"), now.Add(-2*time.Second).UnixMilli())
	if len(after.Table.Times) != 1 {
		t.Fatalf("after query returned %d rows", len(after.Table.Times))
	}

	fake.err = errors.New("docker down")
	now = now.Add(2 * time.Second)
	c.tick(ctx)
	if !c.Latest().DockerErr || len(c.Query(LookupRange("15m"), 0).Events) != 1 {
		t.Fatal("a Docker outage was not reported or produced events")
	}
}

// Two sessions of one project run in separate sandboxes and keep separate
// series; history from before sandboxes were per session is ignored.
func TestCollectorKeepsSandboxesPerSession(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	clock := func() time.Time { return now }
	fake := &fakeContainers{
		running: []Runtime{
			{ProjectID: "p1", SessionID: "s1", ContainerID: "c1"},
			{ProjectID: "p1", SessionID: "s2", ContainerID: "c2"},
		},
		counters: map[string]Counters{
			"c1": {Read: now, MemUsed: 100, MemLimit: 1000},
			"c2": {Read: now, MemUsed: 700, MemLimit: 2000},
		},
	}
	c := New(Options{Containers: fake, CPULimit: 2, Clock: clock})
	c.readHost = func(context.Context) (*Host, error) { return nil, errWarming }
	c.history("sandbox/p1/mem").record(now.UnixMilli(), 5)
	c.tick(t.Context())
	now = now.Add(2 * time.Second)
	fake.counters["c1"] = Counters{Read: now, CPUNanos: 2e9, MemUsed: 300, MemLimit: 1000}
	fake.counters["c2"] = Counters{Read: now, MemUsed: 800, MemLimit: 2000}
	c.tick(t.Context())

	s := c.Session("s1", 5*time.Minute, 0)
	mem, cpu := s.Table.Avg[SandboxMem("s1")], s.Table.Avg[SandboxCPU("s1")]
	if len(mem) != 2 || *mem[0] != 100 || *mem[1] != 300 || cpu[0] != nil || *cpu[1] != 50 {
		t.Fatalf("session memory %v, cpu %v", mem, cpu)
	}
	if s.MemLimit != 1000 || s.CPULimit != 2 {
		t.Fatalf("session limits = %d, %v", s.MemLimit, s.CPULimit)
	}
	if after := c.Session("s1", 5*time.Minute, now.UnixMilli()); len(after.Table.Times) != 1 {
		t.Fatalf("after query returned %d rows", len(after.Table.Times))
	}
	if missing := c.Session("gone", 5*time.Minute, 0); len(missing.Table.Times) != 0 || missing.MemLimit != 0 {
		t.Fatalf("unknown session = %+v", missing)
	}

	series := c.Query(LookupRange("15m"), 0)
	if !slices.Equal(series.Sandboxes, []string{"s1", "s2"}) || series.MemLimits["s2"] != 2000 {
		t.Fatalf("sandboxes = %v, limits = %v", series.Sandboxes, series.MemLimits)
	}
	if other := series.Table.Avg[SandboxMem("s2")]; len(other) != 2 || *other[1] != 800 {
		t.Fatalf("second session memory %v", other)
	}
	if _, ok := series.Table.Avg["sandbox/p1/mem"]; ok {
		t.Fatal("the dashboard query returned project-keyed history")
	}
}

func TestStoreRestoresRollups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mobius.db")
	if err := database.PrepareSQLite(path); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Pool.Close() })
	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Truncate(time.Minute)
	clock := func() time.Time { return now }
	store := NewStore(db.Pool)
	first := New(Options{Store: store, Clock: clock})
	first.record(Snapshot{At: now, Sandboxes: []Sandbox{{ProjectID: "p", SessionID: "s", MemUsed: 10}}})
	first.record(Snapshot{At: now.Add(30 * time.Second), Sandboxes: []Sandbox{{ProjectID: "p", SessionID: "s", MemUsed: 30}}})
	// Crossing into the next minute closes and returns the first bucket.
	rollups := first.record(Snapshot{At: now.Add(time.Minute), Sandboxes: []Sandbox{{ProjectID: "p", SessionID: "s", MemUsed: 50}}})
	if len(rollups) != 1 || rollups[0].Avg != 20 || rollups[0].Max != 30 {
		t.Fatalf("rollups = %+v", rollups)
	}
	if err := store.save(t.Context(), rollups); err != nil {
		t.Fatal(err)
	}
	first.flush()

	now = now.Add(2 * time.Minute)
	second := New(Options{Store: store, Clock: clock})
	if err := second.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	day := second.Query(LookupRange("24h"), 0)
	mem := day.Table.Avg[SandboxMem("s")]
	if len(mem) != 2 || *mem[0] != 20 || *mem[1] != 50 || *day.Table.Max[SandboxMem("s")][0] != 30 {
		t.Fatalf("restored series = %v", day.Table)
	}

	if err := store.prune(t.Context(), now.Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	rows, err := store.load(t.Context(), 0)
	if err != nil || len(rows) != 0 {
		t.Fatalf("after prune: %v, %v", rows, err)
	}
}

func TestRanges(t *testing.T) {
	if r := LookupRange("nope"); r.Name != "15m" || !r.Live() {
		t.Fatalf("fallback = %+v", r)
	}
	if r := LookupRange("24h"); r.Live() || r.Step() != time.Minute || r.Gap() != 150*time.Second {
		t.Fatalf("24h = %+v", r)
	}
}

func TestHostReaderReadsThisMachine(t *testing.T) {
	h := newHostReader(t.TempDir())
	if _, err := h.read(t.Context()); !errors.Is(err, errWarming) {
		t.Fatalf("first read error = %v, want warming", err)
	}
	time.Sleep(250 * time.Millisecond)
	host, err := h.read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(host.Cores) == 0 || host.CPU < 0 || host.CPU > 100 || host.User+host.System+host.Other > host.CPU+1e-6 {
		t.Fatalf("cpu = %+v", host)
	}
	if host.MemTotal == 0 || host.MemUsed > host.MemTotal || host.MemUsed+host.MemCache > host.MemTotal || host.DiskTotal == 0 {
		t.Fatalf("memory or disk = %+v", host)
	}
}
