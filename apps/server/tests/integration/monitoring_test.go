package integration_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	monitoringhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const (
	monitoringSummaryPath = "/api/v1/monitoring/summary"
	monitoringSeriesPath  = "/api/v1/monitoring/series"
)

func getSummary(t *testing.T, client *harness.Client) monitoringhttp.MonitoringSummary {
	t.Helper()
	return harness.Decode[monitoringhttp.MonitoringSummary](t, client.Get(t, monitoringSummaryPath), http.StatusOK)
}

// getSeries queries the series endpoint with pairs of parameter names and values.
func getSeries(t *testing.T, client *harness.Client, params ...string) monitoringhttp.MonitoringSeries {
	t.Helper()
	query := url.Values{}
	for i := 0; i < len(params); i += 2 {
		query.Set(params[i], params[i+1])
	}
	return harness.Decode[monitoringhttp.MonitoringSeries](t,
		client.Get(t, monitoringSeriesPath+"?"+query.Encode()), http.StatusOK)
}

// createNamedSession creates a session and gives it a title.
func createNamedSession(t *testing.T, app *harness.App, client *harness.Client, projectID, title string) string {
	t.Helper()
	s := app.CreateSession(t, client, sessionhttp.CreateSessionInput{ProjectId: projectID})
	client.Patch(t, "/api/v1/sessions/"+s.Id, sessionhttp.UpdateSessionInput{Title: &title}).
		ExpectStatus(t, http.StatusOK)
	return s.Id
}

// setCounters sets what a container reports when it is read at the current time.
func setCounters(app *harness.App, containerID string, counters monitoring.Counters) {
	counters.Read = app.Clock.Now()
	app.Containers.SetStats(containerID, counters)
}

// column builds an expected series column. A nil value is a gap.
func column(values ...any) httpkit.MonitoringSeriesColumn {
	out := make(httpkit.MonitoringSeriesColumn, len(values))
	for i, v := range values {
		switch v := v.(type) {
		case int:
			out[i] = new(float32(v))
		case float64:
			out[i] = new(float32(v))
		}
	}
	return out
}

func formatColumn(c httpkit.MonitoringSeriesColumn) string {
	out := make([]string, len(c))
	for i, v := range c {
		out[i] = "null"
		if v != nil {
			out[i] = fmt.Sprint(*v)
		}
	}
	return "[" + strings.Join(out, " ") + "]"
}

func expectColumn(t *testing.T, name string, got, want httpkit.MonitoringSeriesColumn) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s = %s, want %s", name, formatColumn(got), formatColumn(want))
	}
}

func expectTimestamps(t *testing.T, got monitoringhttp.MonitoringSeries, want ...time.Time) {
	t.Helper()
	ms := make([]int64, len(want))
	for i, at := range want {
		ms[i] = at.UnixMilli()
	}
	if !slices.Equal(got.Timestamps, ms) {
		t.Fatalf("range %s: timestamps = %v, want %v", got.Range, got.Timestamps, ms)
	}
}

// sandboxSeries returns the series of one session.
func sandboxSeries(t *testing.T, s monitoringhttp.MonitoringSeries, sessionID string) monitoringhttp.MonitoringSandboxSeries {
	t.Helper()
	i := slices.IndexFunc(s.Sandboxes, func(sb monitoringhttp.MonitoringSandboxSeries) bool { return sb.SessionId == sessionID })
	if i < 0 {
		t.Fatalf("no series for session %s in %+v", sessionID, s.Sandboxes)
	}
	return s.Sandboxes[i]
}

// metricRollup is one stored minute of history.
type metricRollup struct {
	Series  string
	Bucket  int64
	Avg     float64
	Max     float64
	Samples int
}

func storedRollups(t *testing.T, app *harness.App, series string) []metricRollup {
	t.Helper()
	var rows []metricRollup
	if err := app.DB.WithContext(t.Context()).
		Raw("SELECT * FROM metric_rollups WHERE series = ? ORDER BY bucket", series).Scan(&rows).Error; err != nil {
		t.Fatalf("read metric rollups: %v", err)
	}
	return rows
}

// restoreRollups loads stored history into the collector, as a server start
// does. It is also the only way to give host metrics known values.
func restoreRollups(t *testing.T, app *harness.App, rows []metricRollup) {
	t.Helper()
	if err := app.DB.WithContext(t.Context()).Table("metric_rollups").Create(&rows).Error; err != nil {
		t.Fatalf("store metric rollups: %v", err)
	}
	if err := app.Monitor.Restore(t.Context()); err != nil {
		t.Fatalf("restore metric rollups: %v", err)
	}
}

func TestMonitoringBeforeFirstSample(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, authed, "Website")
	sessionID := createNamedSession(t, app, authed, project.Id, "Fix login")
	started := app.Clock.Now()
	app.Clock.Advance(42 * time.Second)

	// The dashboard can already show the server, its ranges and its sessions.
	got := getSummary(t, authed)
	if got.Server.Version == "" {
		t.Fatal("server version is empty")
	}
	want := monitoringhttp.MonitoringSummary{
		Available: true,
		Server: httpkit.SystemStatus{
			Ready: true, Status: httpkit.SystemStatusStatusOk, StartedAt: started, UptimeSeconds: 42,
			Version: got.Server.Version,
		},
		TotalSandboxes: 1,
		Sandboxes: []monitoringhttp.MonitoringSandbox{{
			SessionId: sessionID, Name: "Fix login", ProjectId: &project.Id, ProjectName: &project.Name,
			Slot: 1, Status: "Stopped",
		}},
		Ranges: []monitoringhttp.MonitoringRangeOption{
			{Name: "15m", Label: "15m", SpanMs: 900_000, PollMs: 2_000, Live: true},
			{Name: "1h", Label: "1h", SpanMs: 3_600_000, PollMs: 15_000},
			{Name: "6h", Label: "6h", SpanMs: 21_600_000, PollMs: 60_000},
			{Name: "24h", Label: "24h", SpanMs: 86_400_000, PollMs: 60_000},
			{Name: "7d", Label: "7d", SpanMs: 604_800_000, PollMs: 300_000},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summary = %+v\nwant %+v", got, want)
	}

	// Charts get empty lists, not null.
	empty := column()
	wantSeries := monitoringhttp.MonitoringSeries{
		Range: "15m", Live: true, PollMs: 2_000, GapMs: 25_000, SpanMs: 900_000, NowMs: app.Clock.Now().UnixMilli(),
		Timestamps: []int64{}, Sandboxes: []monitoringhttp.MonitoringSandboxSeries{}, Events: []monitoringhttp.MonitoringEvent{},
		Host: monitoringhttp.MonitoringHostSeries{
			Cpu: empty, User: empty, System: empty, Other: empty, MemUsed: empty, MemCache: empty,
		},
	}
	if series := getSeries(t, authed); !reflect.DeepEqual(series, wantSeries) {
		t.Fatalf("series = %+v\nwant %+v", series, wantSeries)
	}

	app.StopSystem()
	if server := getSummary(t, authed).Server; server.Ready || server.Status != httpkit.SystemStatusStatusUnavailable {
		t.Fatalf("server after stop = %+v, want unavailable", server)
	}
}

func TestMonitoringSummaryReportsUsage(t *testing.T) {
	t.Parallel()

	app := harness.New(t) // Each sandbox may use 2 CPUs.
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	website := app.CreateProject(t, authed, "Website")
	backend := app.CreateProject(t, authed, "Backend")
	login := createNamedSession(t, app, authed, website.Id, "Fix login")
	idle := createNamedSession(t, app, authed, website.Id, "Idle")
	search := createNamedSession(t, app, authed, backend.Id, "Add search")
	app.Containers.SetRunning([]monitoring.Runtime{
		{SessionID: "deleted", ContainerID: "c-deleted", Status: "Up 2 days"},
		{SessionID: search, ContainerID: "c-search"},
		{SessionID: login, ContainerID: "c-login", Status: "Up 3 hours"},
	})
	setCounters(app, "c-login", monitoring.Counters{
		CPUNanos: 5e9, MemUsed: 100 << 20, MemLimit: 4 << 30, PIDs: 3, PIDLimit: 512,
		NetRx: 1_000, NetTx: 0, DiskRead: 4_096, DiskWrite: 100,
	})
	setCounters(app, "c-search", monitoring.Counters{MemUsed: 64 << 20})
	setCounters(app, "c-deleted", monitoring.Counters{})
	app.CollectMetrics(t)

	// Rates need two reads, so the first sample has only absolute values.
	first := getSummary(t, authed)
	if first.Sampled || first.Host != nil || first.SampledAt == nil || !first.SampledAt.Equal(app.Clock.Now()) {
		t.Fatalf("first sample: sampled %v, host %+v, at %v", first.Sampled, first.Host, first.SampledAt)
	}
	wantLogin := monitoringhttp.MonitoringSandbox{
		SessionId: login, Name: "Fix login", ProjectId: &website.Id, ProjectName: &website.Name, Slot: 1,
		Running: true, Status: "Up 3 hours", CpuLimit: 2,
		MemUsedBytes: 100 << 20, MemLimitBytes: 4 << 30, Pids: 3, PidLimit: 512,
	}
	if !reflect.DeepEqual(first.Sandboxes[0], wantLogin) {
		t.Fatalf("first sample = %+v\nwant %+v", first.Sandboxes[0], wantLogin)
	}

	app.Clock.Advance(10 * time.Second)
	setCounters(app, "c-login", monitoring.Counters{
		CPUNanos: 10e9, MemUsed: 300 << 20, MemLimit: 4 << 30, PIDs: 7, PIDLimit: 512,
		NetRx: 6_000, NetTx: 2_500, DiskRead: 24_576, DiskWrite: 50, // The disk counter went backwards.
	})
	setCounters(app, "c-search", monitoring.Counters{CPUNanos: 30e9, MemUsed: 64 << 20})
	setCounters(app, "c-deleted", monitoring.Counters{CPUNanos: 1.25e9, MemUsed: 1 << 20})
	app.CollectMetrics(t)

	got := getSummary(t, authed)
	wantLogin.Warm, wantLogin.Cores, wantLogin.CpuPercent = true, 0.5, 25
	wantLogin.MemUsedBytes, wantLogin.Pids = 300<<20, 7
	wantLogin.NetRxBytesPerSec, wantLogin.NetTxBytesPerSec, wantLogin.DiskReadBytesPerSec = 500, 250, 2_048
	// Running sandboxes come first, in session order, and ones without a session last.
	want := []monitoringhttp.MonitoringSandbox{
		wantLogin,
		{
			SessionId: search, Name: "Add search", ProjectId: &backend.Id, ProjectName: &backend.Name, Slot: 3,
			Running: true, Status: "Running", Warm: true, Cores: 3, CpuPercent: 100, CpuLimit: 2, MemUsedBytes: 64 << 20,
		},
		{
			SessionId: "deleted", Name: "Deleted session",
			Running: true, Status: "Up 2 days", Warm: true, Cores: 0.13, CpuPercent: 6.25, CpuLimit: 2, MemUsedBytes: 1 << 20,
		},
		{SessionId: idle, Name: "Idle", ProjectId: &website.Id, ProjectName: &website.Name, Slot: 2, Status: "Stopped"},
	}
	if !reflect.DeepEqual(got.Sandboxes, want) {
		t.Fatalf("sandboxes = %+v\nwant %+v", got.Sandboxes, want)
	}
	if got.RunningSandboxes != 3 || got.TotalSandboxes != 4 || got.SandboxCoresUsed != 3.63 ||
		got.SandboxMemUsedBytes != 365<<20 || got.DockerError {
		t.Fatalf("totals = %d running of %d, %v cores, %d bytes, docker error %v",
			got.RunningSandboxes, got.TotalSandboxes, got.SandboxCoresUsed, got.SandboxMemUsedBytes, got.DockerError)
	}

	// Host readings come from the machine running the test, so only relations are known.
	host := got.Host
	if !got.Sampled || host == nil || !got.SampledAt.Equal(app.Clock.Now()) {
		t.Fatalf("second sample: sampled %v, host %+v, at %v", got.Sampled, host, got.SampledAt)
	}
	for name, percent := range map[string]float32{
		"cpu": host.CpuPercent, "user": host.UserPercent, "system": host.SystemPercent, "other": host.OtherPercent,
	} {
		if percent < 0 || percent > 100 {
			t.Errorf("host %s = %v%%", name, percent)
		}
	}
	if host.Source == "" || host.MemTotalBytes <= 0 || host.MemUsedBytes <= 0 ||
		host.MemUsedBytes+host.MemCacheBytes > host.MemTotalBytes || host.SwapUsedBytes > host.SwapTotalBytes ||
		host.DiskTotalBytes <= 0 || host.DiskUsedBytes > host.DiskTotalBytes {
		t.Errorf("host = %+v", host)
	}
}

func TestMonitoringUncappedSandboxUsesAllCPUs(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithConfig(func(cfg *config.Config) { cfg.SandboxLimits.CPUs = 0 }))
	_, _, authed := app.BootstrapAndLogin(t)
	app.Containers.SetRunning([]monitoring.Runtime{{SessionID: "s1", ContainerID: "c1"}})
	setCounters(app, "c1", monitoring.Counters{OnlineCPUs: 4})
	app.CollectMetrics(t)
	app.Clock.Advance(2 * time.Second)
	setCounters(app, "c1", monitoring.Counters{OnlineCPUs: 4, CPUNanos: 2e9})
	app.CollectMetrics(t)

	if sb := getSummary(t, authed).Sandboxes[0]; sb.CpuLimit != 4 || sb.Cores != 1 || sb.CpuPercent != 25 {
		t.Fatalf("sandbox = %+v, want 1 of 4 cores", sb)
	}
}

func TestMonitoringSummaryETag(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, authed, "Website")
	// Host metrics appear with the second sample, so later ones differ only in time.
	app.CollectMetrics(t)
	app.Clock.Advance(2 * time.Second)
	app.CollectMetrics(t)

	etag := authed.Get(t, monitoringSummaryPath).ExpectStatus(t, http.StatusOK).
		ExpectHeader(t, "Cache-Control", "private, no-cache").Header.Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatalf("ETag = %q, want a weak tag", etag)
	}
	for _, match := range []string{etag, strings.TrimPrefix(etag, "W/"), `"other", ` + etag, "*"} {
		resp := authed.WithHeader("If-None-Match", match).Get(t, monitoringSummaryPath).
			ExpectStatus(t, http.StatusNotModified).ExpectHeader(t, "ETag", etag)
		if len(resp.Body) != 0 {
			t.Fatalf("304 for %s has a body: %s", match, resp.Body)
		}
	}
	conditional := func(what, old string) string {
		t.Helper()
		resp := authed.WithHeader("If-None-Match", old).Get(t, monitoringSummaryPath).ExpectStatus(t, http.StatusOK)
		if next := resp.Header.Get("ETag"); next != old {
			return next
		}
		t.Fatalf("%s kept ETag %s", what, old)
		return ""
	}

	app.Clock.Advance(2 * time.Second)
	app.CollectMetrics(t)
	sampled := conditional("a new sample", etag)

	// A new session shows up without waiting for the next sample.
	app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id})
	conditional("a new session", sampled)
}

func TestMonitoringLiveSeries(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, authed, "Website")
	login := createNamedSession(t, app, authed, project.Id, "Fix login")
	search := createNamedSession(t, app, authed, project.Id, "Add search")
	loginRuntime := monitoring.Runtime{ProjectID: project.Id, SessionID: login, ContainerID: "c-login"}
	searchRuntime := monitoring.Runtime{ProjectID: project.Id, SessionID: search, ContainerID: "c-search"}

	start := app.Clock.Now()
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	app.Containers.SetRunning([]monitoring.Runtime{loginRuntime})
	setCounters(app, "c-login", monitoring.Counters{CPUNanos: 1e9, MemUsed: 100, MemLimit: 1_000})
	app.CollectMetrics(t)

	app.Clock.Set(at(2))
	setCounters(app, "c-login", monitoring.Counters{CPUNanos: 3e9, MemUsed: 300, MemLimit: 1_000})
	app.CollectMetrics(t)

	// The login container restarts, which resets its counters, and search starts.
	app.Clock.Set(at(4))
	app.Containers.SetRunning([]monitoring.Runtime{loginRuntime, searchRuntime})
	setCounters(app, "c-login", monitoring.Counters{CPUNanos: 1e6, MemUsed: 200, MemLimit: 1_000})
	setCounters(app, "c-search", monitoring.Counters{MemUsed: 700, MemLimit: 2_000})
	app.CollectMetrics(t)

	app.Clock.Set(at(6))
	app.Containers.SetRunning([]monitoring.Runtime{searchRuntime})
	setCounters(app, "c-search", monitoring.Counters{CPUNanos: 1e9, MemUsed: 800, MemLimit: 2_000})
	app.CollectMetrics(t)

	// A value that was not measured is a gap, never zero.
	got := getSeries(t, authed, "range", "15m")
	expectTimestamps(t, got, at(0), at(2), at(4), at(6))
	l, s := sandboxSeries(t, got, login), sandboxSeries(t, got, search)
	expectColumn(t, "login cpu", l.Cpu, column(nil, 50, nil, nil))
	expectColumn(t, "login mem", l.Mem, column(100, 300, 200, nil))
	expectColumn(t, "search cpu", s.Cpu, column(nil, nil, nil, 25))
	expectColumn(t, "search mem", s.Mem, column(nil, nil, 700, 800))
	if l.Name != "Fix login" || l.Slot != 1 || l.MemLimitBytes != 1_000 ||
		s.Name != "Add search" || s.Slot != 2 || s.MemLimitBytes != 2_000 {
		t.Fatalf("sandbox series = %+v", got.Sandboxes)
	}
	if got.Sandboxes[0].SessionId > got.Sandboxes[1].SessionId {
		t.Fatalf("sandbox series are not ordered by session: %+v", got.Sandboxes)
	}
	searchStarted := monitoringhttp.MonitoringEvent{Kind: "started", SessionId: search, TimestampMs: at(4).UnixMilli()}
	loginStopped := monitoringhttp.MonitoringEvent{Kind: "stopped", SessionId: login, TimestampMs: at(6).UnixMilli()}
	if want := []monitoringhttp.MonitoringEvent{searchStarted, loginStopped}; !slices.Equal(got.Events, want) {
		t.Fatalf("events = %+v, want %+v", got.Events, want)
	}
	if got.Host.Peak != nil || got.MemTotalBytes <= 0 {
		t.Fatalf("live series: peak %v, host memory %d", got.Host.Peak, got.MemTotalBytes)
	}
	for name, values := range map[string]httpkit.MonitoringSeriesColumn{
		"cpu": got.Host.Cpu, "user": got.Host.User, "system": got.Host.System, "other": got.Host.Other,
		"mem_used": got.Host.MemUsed, "mem_cache": got.Host.MemCache,
	} {
		if len(values) != 4 || values[0] != nil || values[1] == nil || values[2] == nil || values[3] == nil {
			t.Errorf("host %s = %s, want a gap and three values", name, formatColumn(values))
		}
	}

	// from is inclusive and to is exclusive, for samples and events.
	window := getSeries(t, authed, "from", at(2).Format(time.RFC3339), "to", at(6).Format(time.RFC3339))
	expectTimestamps(t, window, at(2), at(4))
	expectColumn(t, "login mem in the window", sandboxSeries(t, window, login).Mem, column(300, 200))
	if !slices.Equal(window.Events, []monitoringhttp.MonitoringEvent{searchStarted}) {
		t.Fatalf("events in the window = %+v", window.Events)
	}
	// A viewer appends new points by asking from just after its last one.
	next := getSeries(t, authed, "from", at(4).Add(time.Millisecond).Format(time.RFC3339Nano))
	expectTimestamps(t, next, at(6))
	if !slices.Equal(next.Events, []monitoringhttp.MonitoringEvent{loginStopped}) {
		t.Fatalf("new events = %+v", next.Events)
	}

	// Everything leaves the live range after 15 minutes.
	app.Clock.Set(at(7).Add(15 * time.Minute))
	old := getSeries(t, authed)
	expectTimestamps(t, old)
	if len(old.Sandboxes) != 0 || len(old.Events) != 0 || old.NowMs != app.Clock.Now().UnixMilli() {
		t.Fatalf("expired live series = %+v", old)
	}
}

func TestMonitoringSeriesBucketsByRange(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	start := app.Clock.Now()
	app.Containers.SetRunning([]monitoring.Runtime{{SessionID: "s1", ContainerID: "c1"}})
	for _, sample := range []struct {
		after time.Duration
		mem   uint64
	}{{0, 100}, {10 * time.Second, 300}, {20 * time.Second, 500}, {70 * time.Second, 800}} {
		app.Clock.Set(start.Add(sample.after))
		setCounters(app, "c1", monitoring.Counters{MemUsed: sample.mem})
		app.CollectMetrics(t)
	}

	minutes := []time.Time{start, start.Add(time.Minute)}
	for _, tc := range []struct {
		name                  string
		pollMs, gapMs, spanMs int64
		times                 []time.Time
		mem                   httpkit.MonitoringSeriesColumn
	}{
		{"1h", 15_000, 37_500, 3_600_000, []time.Time{start, start.Add(15 * time.Second), start.Add(time.Minute)}, column(200, 500, 800)},
		{"6h", 60_000, 150_000, 21_600_000, minutes, column(300, 800)},
		{"24h", 60_000, 150_000, 86_400_000, minutes, column(300, 800)},
		{"7d", 300_000, 750_000, 604_800_000, []time.Time{start}, column(425)},
	} {
		got := getSeries(t, authed, "range", tc.name)
		if string(got.Range) != tc.name || got.Live || got.PollMs != tc.pollMs || got.GapMs != tc.gapMs || got.SpanMs != tc.spanMs {
			t.Fatalf("range %s = %+v", tc.name, got)
		}
		expectTimestamps(t, got, tc.times...)
		expectColumn(t, tc.name+" mem", sandboxSeries(t, got, "s1").Mem, tc.mem)
		if got.Host.Peak == nil || len(*got.Host.Peak) != len(tc.times) {
			t.Fatalf("range %s: host peak = %v, want %d values", tc.name, got.Host.Peak, len(tc.times))
		}
	}
}

func TestMonitoringSavesHistoryByMinute(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.Containers.SetRunning([]monitoring.Runtime{{SessionID: "s1", ContainerID: "c1"}})
	series := monitoring.SandboxMem("s1")
	first := app.Clock.Now()
	setCounters(app, "c1", monitoring.Counters{MemUsed: 100})
	app.CollectMetrics(t)
	app.Clock.Advance(20 * time.Second)
	setCounters(app, "c1", monitoring.Counters{MemUsed: 400})
	app.CollectMetrics(t)

	// Stopping the collector saves the minute that is still open.
	firstMinute := metricRollup{Series: series, Bucket: first.UnixMilli(), Avg: 250, Max: 400, Samples: 2}
	if got := storedRollups(t, app, series); !slices.Equal(got, []metricRollup{firstMinute}) {
		t.Fatalf("stored after stop = %+v, want %+v", got, firstMinute)
	}

	// A running collector saves each minute once the next one begins.
	if err := app.DB.WithContext(t.Context()).Exec("DELETE FROM metric_rollups").Error; err != nil {
		t.Fatalf("clear metric rollups: %v", err)
	}
	app.Clock.Advance(40 * time.Second)
	setCounters(app, "c1", monitoring.Counters{MemUsed: 700})
	stop := app.StartMonitor(t)
	harness.Eventually(t, "the closed minute to be saved", func() bool { return len(storedRollups(t, app, series)) > 0 })
	if got := storedRollups(t, app, series); !slices.Equal(got, []metricRollup{firstMinute}) {
		t.Fatalf("stored while running = %+v, want %+v", got, firstMinute)
	}
	stop()
	secondMinute := metricRollup{Series: series, Bucket: first.Add(time.Minute).UnixMilli(), Avg: 700, Max: 700, Samples: 1}
	if got := storedRollups(t, app, series); !slices.Equal(got, []metricRollup{firstMinute, secondMinute}) {
		t.Fatalf("stored after the second stop = %+v, want %+v", got, []metricRollup{firstMinute, secondMinute})
	}
}

func TestMonitoringSeriesRestoresHistory(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	now := app.Clock.Now()
	days, tenHours, threeHours := now.Add(-72*time.Hour), now.Add(-10*time.Hour), now.Add(-3*time.Hour)
	later := threeHours.Add(time.Minute)
	restoreRollups(t, app, []metricRollup{
		{Series: monitoring.HostCPU, Bucket: now.Add(-8 * 24 * time.Hour).UnixMilli(), Avg: 99, Max: 99, Samples: 1},
		{Series: monitoring.HostCPU, Bucket: days.UnixMilli(), Avg: 5, Max: 6, Samples: 30},
		{Series: monitoring.HostCPU, Bucket: tenHours.UnixMilli(), Avg: 7.5, Max: 8, Samples: 30},
		{Series: monitoring.HostCPU, Bucket: threeHours.UnixMilli(), Avg: 10, Max: 20, Samples: 30},
		{Series: monitoring.HostCPU, Bucket: later.UnixMilli(), Avg: 50, Max: 90, Samples: 10},
		{Series: monitoring.SandboxMem("gone"), Bucket: threeHours.UnixMilli(), Avg: 640, Max: 640, Samples: 1},
		// Older releases stored usage per project. It must not add points to a chart.
		{Series: "sandbox/k3v9x1m7q2ab/mem", Bucket: later.Add(time.Minute).UnixMilli(), Avg: 1, Max: 1, Samples: 1},
	})

	for _, tc := range []struct {
		name      string
		times     []time.Time
		cpu, peak httpkit.MonitoringSeriesColumn
		mem       httpkit.MonitoringSeriesColumn
	}{
		{"6h", []time.Time{threeHours, later}, column(10, 50), column(20, 90), column(640, nil)},
		{"24h", []time.Time{tenHours, threeHours, later}, column(7.5, 10, 50), column(8, 20, 90), column(nil, 640, nil)},
		// Five-minute averages weigh each minute by its number of samples.
		{"7d", []time.Time{days, tenHours, threeHours}, column(5, 7.5, 20), column(6, 8, 90), column(nil, nil, 640)},
	} {
		got := getSeries(t, authed, "range", tc.name)
		expectTimestamps(t, got, tc.times...)
		expectColumn(t, tc.name+" cpu", got.Host.Cpu, tc.cpu)
		expectColumn(t, tc.name+" peak", *got.Host.Peak, tc.peak)
		expectColumn(t, tc.name+" user", got.Host.User, make(httpkit.MonitoringSeriesColumn, len(tc.times)))
		if len(got.Sandboxes) != 1 {
			t.Fatalf("range %s: sandboxes = %+v, want only the deleted session", tc.name, got.Sandboxes)
		}
		gone := sandboxSeries(t, got, "gone")
		if gone.Name != "Deleted session" || gone.Slot != 0 {
			t.Fatalf("range %s: deleted session = %+v", tc.name, gone)
		}
		expectColumn(t, tc.name+" mem", gone.Mem, tc.mem)
	}

	// Only minutes are stored, so the finer ranges start empty.
	for _, name := range []string{"15m", "1h"} {
		got := getSeries(t, authed, "range", name)
		expectTimestamps(t, got)
		if len(got.Sandboxes) != 0 {
			t.Fatalf("range %s: sandboxes = %+v", name, got.Sandboxes)
		}
	}
}

func TestMonitoringSeriesDownsampling(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	start := app.Clock.Now().Add(-time.Hour)
	minute := func(i int) time.Time { return start.Add(time.Duration(i) * time.Minute) }
	const count = 32
	var rows []metricRollup
	for i := range count {
		add := func(series string, avg, peak float64) {
			rows = append(rows, metricRollup{Series: series, Bucket: minute(i).UnixMilli(), Avg: avg, Max: peak, Samples: 1})
		}
		add(monitoring.SandboxMem("s1"), float64(100*i), float64(100*i))
		if i == 4 {
			add(monitoring.HostUser, 7, 7) // The only sample of user time, where total CPU is missing.
			continue
		}
		add(monitoring.HostCPU, float64(i), float64(2*i))
	}
	restoreRollups(t, app, rows)

	// Each point covers two minutes, has the time of the second one and skips gaps.
	var times []time.Time
	var cpu, peak, user, mem []any
	for i := 0; i < count; i += 2 {
		times = append(times, minute(i+1))
		peak = append(peak, 2*(i+1))
		mem = append(mem, 100*i+50)
		if i == 4 {
			cpu, user = append(cpu, 5), append(user, 7)
		} else {
			cpu, user = append(cpu, float64(i)+0.5), append(user, nil)
		}
	}
	got := getSeries(t, authed, "range", "6h", "max_points", "16")
	expectTimestamps(t, got, times...)
	expectColumn(t, "cpu", got.Host.Cpu, column(cpu...))
	expectColumn(t, "peak", *got.Host.Peak, column(peak...))
	expectColumn(t, "user", got.Host.User, column(user...))
	expectColumn(t, "mem", sandboxSeries(t, got, "s1").Mem, column(mem...))

	// Nothing is merged when the points already fit, and a window counts only its own.
	if full := getSeries(t, authed, "range", "6h", "max_points", "32"); len(full.Timestamps) != count {
		t.Fatalf("max_points=32 returned %d points, want %d", len(full.Timestamps), count)
	}
	window := getSeries(t, authed, "range", "6h", "max_points", "16",
		"from", minute(10).Format(time.RFC3339), "to", minute(12).Format(time.RFC3339))
	expectTimestamps(t, window, minute(10), minute(11))
	expectColumn(t, "cpu in the window", window.Host.Cpu, column(10, 11))
}

func TestMonitoringSeriesValidation(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	for _, tc := range []struct {
		name   string
		query  string
		fields map[string]string
	}{
		{"unsupported range", "range=2h", map[string]string{"range": "invalid"}},
		{"empty range", "range=", map[string]string{"range": "invalid"}},
		{"repeated range", "range=1h&range=6h", map[string]string{"range": "invalid"}},
		{"from is not a time", "from=yesterday", map[string]string{"from": "invalid"}},
		{"from in Unix milliseconds", "from=1796126400000", map[string]string{"from": "invalid"}},
		{"from before 1970", "from=1969-12-31T23:59:59Z", map[string]string{"from": "invalid"}},
		{"to is not a time", "to=now", map[string]string{"to": "invalid"}},
		{"empty window", "from=2026-12-01T12:00:00Z&to=2026-12-01T12:00:00Z", map[string]string{"to": "invalid"}},
		{"reversed window", "from=2026-12-01T12:00:00Z&to=2026-12-01T11:00:00Z", map[string]string{"to": "invalid"}},
		{"too few points", "max_points=15", map[string]string{"max_points": "invalid"}},
		{"too many points", "max_points=501", map[string]string{"max_points": "invalid"}},
		{"points are not a number", "max_points=many", map[string]string{"max_points": "invalid"}},
		{"unknown parameter", "after=5", map[string]string{"after": "unknown"}},
		{"several errors", "range=2h&max_points=0&after=5", map[string]string{
			"range": "invalid", "max_points": "invalid", "after": "unknown",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authed.Get(t, monitoringSeriesPath+"?"+tc.query).ExpectInvalid(t, tc.fields)
		})
	}

	// The limits themselves are valid.
	getSeries(t, authed, "max_points", "16")
	getSeries(t, authed, "max_points", "500")
}

func TestMonitoringDockerOutage(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	start := app.Clock.Now()
	app.Containers.SetRunning([]monitoring.Runtime{{SessionID: "s1", ContainerID: "c1"}})
	setCounters(app, "c1", monitoring.Counters{MemUsed: 100})
	app.CollectMetrics(t)

	app.Containers.FailRunning(errors.New("docker is down"))
	app.Clock.Advance(2 * time.Second)
	app.CollectMetrics(t)
	if got := getSummary(t, authed); !got.DockerError || !got.Sampled || got.RunningSandboxes != 0 {
		t.Fatalf("summary during the outage = %+v, want a Docker error next to host metrics", got)
	}

	app.Containers.FailRunning(nil)
	app.Clock.Advance(2 * time.Second)
	setCounters(app, "c1", monitoring.Counters{MemUsed: 300})
	app.CollectMetrics(t)
	if got := getSummary(t, authed); got.DockerError || got.RunningSandboxes != 1 {
		t.Fatalf("summary after the outage = %+v", got)
	}

	// The sandbox kept running, so the outage is a gap and not a stop and a start.
	got := getSeries(t, authed)
	expectTimestamps(t, got, start, start.Add(2*time.Second), start.Add(4*time.Second))
	expectColumn(t, "mem", sandboxSeries(t, got, "s1").Mem, column(100, nil, 300))
	if len(got.Events) != 0 {
		t.Fatalf("events = %+v, want none", got.Events)
	}
}

func TestMonitoringSkipsContainerThatJustStopped(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	app.Containers.SetRunning([]monitoring.Runtime{
		{SessionID: "s1", ContainerID: "c1"}, {SessionID: "s2", ContainerID: "c2"},
	})
	setCounters(app, "c2", monitoring.Counters{MemUsed: 200})
	app.Containers.FailStats("c1", errors.New("no such container"))
	app.CollectMetrics(t)

	got := getSummary(t, authed)
	if got.DockerError || got.RunningSandboxes != 1 || got.SandboxMemUsedBytes != 200 || got.Sandboxes[0].SessionId != "s2" {
		t.Fatalf("summary = %+v, want only s2", got)
	}
}

// The chart palette has eight colors. Later sessions share slot 0.
func TestMonitoringChartSlots(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, authed, "Website")
	want := map[string]int{}
	var runtimes []monitoring.Runtime
	for i := range 9 {
		s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id})
		want[s.Id] = (i + 1) % 9
		runtimes = append(runtimes, monitoring.Runtime{SessionID: s.Id, ContainerID: "c-" + s.Id})
		setCounters(app, "c-"+s.Id, monitoring.Counters{MemUsed: 1})
	}
	app.Containers.SetRunning(runtimes)
	app.CollectMetrics(t)

	summary, series := map[string]int{}, map[string]int{}
	for _, sb := range getSummary(t, authed).Sandboxes {
		summary[sb.SessionId] = sb.Slot
	}
	for _, sb := range getSeries(t, authed).Sandboxes {
		series[sb.SessionId] = sb.Slot
	}
	if !reflect.DeepEqual(summary, want) || !reflect.DeepEqual(series, want) {
		t.Fatalf("slots: summary %v, series %v, want %v", summary, series, want)
	}
}

func TestMonitoringSurvivesDatabaseFailures(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	app.Containers.SetRunning([]monitoring.Runtime{{SessionID: "s1", ContainerID: "c1"}})
	setCounters(app, "c1", monitoring.Counters{MemUsed: 100})
	app.CollectMetrics(t)

	// Names come from the database, but the metrics do not need it.
	for _, table := range []string{"project_sessions", "projects"} {
		app.BreakTable(t, table)
		if got := getSummary(t, authed); got.RunningSandboxes != 1 || len(got.Sandboxes) != 1 || got.SandboxMemUsedBytes != 100 {
			t.Fatalf("summary without %s = %+v", table, got)
		}
		expectColumn(t, "mem without "+table, sandboxSeries(t, getSeries(t, authed), "s1").Mem, column(100))
	}

	// Live metrics also continue when a finished minute cannot be saved.
	app.BreakTable(t, "metric_rollups")
	app.Clock.Advance(time.Minute)
	setCounters(app, "c1", monitoring.Counters{MemUsed: 300})
	app.CollectMetrics(t)
	expectColumn(t, "mem without metric_rollups", sandboxSeries(t, getSeries(t, authed), "s1").Mem, column(100, 300))
}

// The collector samples every 2 seconds while someone watches and every 10
// seconds otherwise. Its timer runs on real time, so this test takes 2 seconds.
func TestMonitoringViewersSpeedUpSampling(t *testing.T) {
	t.Parallel()

	for _, path := range []string{monitoringSummaryPath, monitoringSeriesPath} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			app := harness.New(t)
			_, _, authed := app.BootstrapAndLogin(t)
			authed.Get(t, path).ExpectStatus(t, http.StatusOK)
			app.StartMonitor(t)
			started := time.Now()
			app.Clock.Advance(2 * time.Second)
			now := app.Clock.Now()
			harness.Eventually(t, "a second sample", func() bool { return app.Monitor.Latest().At.Equal(now) })
			if waited := time.Since(started); waited > 8*time.Second {
				t.Fatalf("second sample took %v, want about 2s", waited)
			}
		})
	}
}

func TestMonitoringNamesOnlyOwnSessions(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, authed, "Website")
	stopped := createNamedSession(t, app, authed, project.Id, "Private plan")
	running := createNamedSession(t, app, authed, project.Id, "Secret work")
	err := app.DB.WithContext(t.Context()).Exec("UPDATE project_sessions SET owner_id = ?", app.SeedOtherUser(t).String()).Error
	if err != nil {
		t.Fatal(err)
	}
	app.Containers.SetRunning([]monitoring.Runtime{{SessionID: running, ContainerID: "c1"}})
	setCounters(app, "c1", monitoring.Counters{MemUsed: 100})
	app.CollectMetrics(t)

	// A running container still counts towards the host's load, but without the
	// other account's session name. Its stopped sessions do not appear at all.
	got := getSummary(t, authed)
	if len(got.Sandboxes) != 1 || got.Sandboxes[0].SessionId != running || got.Sandboxes[0].Name != "Deleted session" || got.Sandboxes[0].ProjectId != nil {
		t.Errorf("sandboxes = %+v, want only an unnamed running one, not %s", got.Sandboxes, stopped)
	}
	if name := sandboxSeries(t, getSeries(t, authed), running).Name; name != "Deleted session" {
		t.Errorf("series name = %q", name)
	}
}

func TestMonitoringRequiresAuth(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	paths := []string{monitoringSummaryPath, monitoringSeriesPath}
	for _, path := range paths {
		app.Client().Get(t, path).ExpectProblem(t, http.StatusConflict, "onboarding_required")
	}
	app.BootstrapOwner(t, harness.DefaultOwner())
	for _, path := range paths {
		app.Client().Get(t, path).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
		app.Client().WithBearer("not-a-token").Get(t, path).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	}
}
