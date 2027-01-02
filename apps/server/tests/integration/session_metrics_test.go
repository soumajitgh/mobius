package integration_test

import (
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

// recordUsage sets the session container's counters and samples them.
func recordUsage(t *testing.T, app *harness.App, cpu time.Duration, memory uint64) {
	t.Helper()
	app.Containers.SetStats("container-1", monitoring.Counters{
		Read: app.Clock.Now(), CPUNanos: uint64(cpu), MemUsed: memory, MemLimit: 4 << 30,
	})
	app.CollectMetrics(t)
}

func readMetrics(t *testing.T, client *harness.Client, id string, query url.Values) sessionhttp.SessionMetrics {
	t.Helper()
	return harness.Decode[sessionhttp.SessionMetrics](t,
		client.Get(t, sessionPath(id, "/metrics?"+query.Encode())), http.StatusOK)
}

func TestSessionMetricsReportSandboxUsage(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	start := app.Clock.Now()

	empty := sessionhttp.SessionMetrics{
		NowMs: start.UnixMilli(), SpanMs: 300_000, PollMs: 2_000, GapMs: 25_000,
		Timestamps: []int64{}, Cpu: httpkit.MonitoringSeriesColumn{}, Mem: httpkit.MonitoringSeriesColumn{},
	}
	if got := readMetrics(t, authed, s.Id, nil); !reflect.DeepEqual(got, empty) {
		t.Errorf("metrics before the first sample = %+v", got)
	}

	// Another session's sandbox must not show up in this one's metrics.
	app.Containers.SetRunning([]monitoring.Runtime{
		{ProjectID: s.ProjectId, SessionID: s.Id, ContainerID: "container-1"},
		{ProjectID: s.ProjectId, SessionID: "otherotherxx", ContainerID: "container-2"},
	})
	app.Containers.SetStats("container-2", monitoring.Counters{Read: start, CPUNanos: 1, MemUsed: 999, MemLimit: 999})

	// Each sandbox may use two cores, so 5 s of CPU time in 10 s is 25%.
	recordUsage(t, app, 0, 100)
	app.Clock.Advance(10 * time.Second)
	recordUsage(t, app, 5*time.Second, 200)
	app.Clock.Advance(10 * time.Second)
	recordUsage(t, app, 20*time.Second, 300)
	// A restarted container counts from zero, so this sample has no rate.
	app.Clock.Advance(10 * time.Second)
	recordUsage(t, app, time.Second, 50)

	at := func(offset time.Duration) int64 { return start.Add(offset).UnixMilli() }
	want := empty
	want.NowMs = at(30 * time.Second)
	want.Timestamps = []int64{at(0), at(10 * time.Second), at(20 * time.Second), at(30 * time.Second)}
	want.Cpu = httpkit.MonitoringSeriesColumn{nil, new(float32(25)), new(float32(75)), nil}
	want.Mem = httpkit.MonitoringSeriesColumn{new(float32(100)), new(float32(200)), new(float32(300)), new(float32(50))}
	want.MemLimitBytes, want.CpuLimit = 4<<30, 2
	if got := readMetrics(t, authed, s.Id, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("metrics = %+v\nwant %+v", got, want)
	}

	// Only the last five minutes are kept in view.
	app.Clock.Set(start.Add(5*time.Minute + 15*time.Second))
	if got := readMetrics(t, authed, s.Id, nil); !slices.Equal(got.Timestamps, want.Timestamps[2:]) || len(got.Cpu) != 2 || len(got.Mem) != 2 {
		t.Errorf("metrics five minutes later = %+v", got)
	}
}

func TestSessionMetricsTimeWindow(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	app.Containers.SetRunning([]monitoring.Runtime{{ProjectID: s.ProjectId, SessionID: s.Id, ContainerID: "container-1"}})
	start := app.Clock.Now()
	for i := range 4 {
		app.Clock.Set(start.Add(time.Duration(i) * 10 * time.Second))
		recordUsage(t, app, 0, uint64(100*i))
	}

	second := func(n int) time.Time { return start.Add(time.Duration(n) * time.Second) }
	for _, tc := range []struct {
		name     string
		from, to string
		want     []int // seconds after start
	}{
		{"from is inclusive", second(10).Format(time.RFC3339), "", []int{10, 20, 30}},
		{"to is exclusive", "", second(20).Format(time.RFC3339), []int{0, 10}},
		{"both", second(10).Format(time.RFC3339), second(30).Format(time.RFC3339), []int{10, 20}},
		{"milliseconds", second(10).Add(time.Millisecond).Format(time.RFC3339Nano), "", []int{20, 30}},
		{"other time zone", second(20).In(time.FixedZone("", 2*60*60)).Format(time.RFC3339), "", []int{20, 30}},
		{"without samples", second(31).Format(time.RFC3339), "", []int{}},
	} {
		query := url.Values{}
		if tc.from != "" {
			query.Set("from", tc.from)
		}
		if tc.to != "" {
			query.Set("to", tc.to)
		}
		got := readMetrics(t, authed, s.Id, query)
		timestamps, memory := []int64{}, []float32{}
		for _, n := range tc.want {
			timestamps, memory = append(timestamps, second(n).UnixMilli()), append(memory, float32(10*n))
		}
		values := []float32{}
		for _, v := range got.Mem {
			values = append(values, *v)
		}
		if !slices.Equal(got.Timestamps, timestamps) || !slices.Equal(values, memory) || len(got.Cpu) != len(timestamps) {
			t.Errorf("%s: timestamps %v, memory %v, %d CPU values\nwant %v, %v", tc.name, got.Timestamps, values, len(got.Cpu), timestamps, memory)
		}
	}
}

func TestSessionMetricsRejectInvalidBounds(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	for query, field := range map[string]string{
		"from=yesterday":            "from",
		"to=1764590400":             "to",
		"from=2026-12-01":           "from",
		"from=1969-12-31T23:59:59Z": "from",
		"from=2026-12-01T12:00:00Z&to=2026-12-01T11:59:59Z": "to",
		"from=2026-12-01T12:00:00Z&to=2026-12-01T12:00:00Z": "to",
	} {
		t.Run(query, func(t *testing.T) {
			authed.Get(t, sessionPath(s.Id, "/metrics?"+query)).ExpectInvalid(t, map[string]string{field: "invalid"})
		})
	}
}
