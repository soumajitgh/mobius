package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	"github.com/soumajitgh/mobius/server/internal/platform/event"
	"go.uber.org/zap"
)

type fakeMonitor struct {
	snap    metrics.Snapshot
	series  metrics.Series
	session map[string]metrics.SessionSeries
	touched int
	after   int64
}

func (f *fakeMonitor) Latest() metrics.Snapshot { return f.snap }
func (f *fakeMonitor) Touch()                   { f.touched++ }
func (f *fakeMonitor) Session(id string, span time.Duration, after int64) metrics.SessionSeries {
	f.after = after
	return f.session[id]
}
func (f *fakeMonitor) Query(r metrics.Range, after int64) metrics.Series {
	f.after = after
	s := f.series
	s.Range = r
	return s
}

type monitorProjects []project.Project

func (p monitorProjects) Create(context.Context, project.CreateRequest) (*project.Project, error) {
	return nil, nil
}
func (p monitorProjects) Get(context.Context, string) (*project.Project, error) { return nil, nil }
func (p monitorProjects) List(context.Context) ([]project.Project, error)       { return p, nil }
func (p monitorProjects) Delete(context.Context, string) error                  { return nil }
func (p monitorProjects) SetStarred(context.Context, string, bool) error        { return nil }
func (p monitorProjects) Update(context.Context, string, project.UpdateRequest) error {
	return nil
}

type monitorSessions []session.Session

func (s monitorSessions) Create(context.Context, session.CreateRequest) (*session.Session, error) {
	return nil, nil
}
func (s monitorSessions) Start(context.Context, string) error                   { return nil }
func (s monitorSessions) Get(context.Context, string) (*session.Session, error) { return nil, nil }
func (s monitorSessions) List(context.Context, string) ([]session.Session, error) {
	return s, nil
}
func (s monitorSessions) Delete(context.Context, string) error { return nil }

const (
	busyProject = "busyproject1"
	idleProject = "idleproject1"
	busySession = "busysession1"
	idleSession = "idlesession1"
)

func monitoringFixture(t *testing.T) (*fakeMonitor, http.Handler) {
	t.Helper()
	now := time.UnixMilli(1_700_000_000_000)
	v := func(f float64) *float64 { return &f }
	monitor := &fakeMonitor{
		snap: metrics.Snapshot{
			At: now,
			Host: &metrics.Host{
				Source: "Linux host", CPU: 42.4,
				MemTotal: 16 << 30, MemUsed: 4 << 30, MemCache: 2 << 30, DiskTotal: 100 << 30, DiskUsed: 90 << 30,
				Load1: 1.5,
			},
			Sandboxes: []metrics.Sandbox{{
				ProjectID: busyProject, SessionID: busySession, ContainerID: "c", Status: "Up 3 minutes", Warm: true,
				CPU: 25, Cores: 0.5, CPULimit: 2, MemUsed: 1900 << 20, MemLimit: 2 << 30, PIDs: 12, PIDLimit: 512,
				NetRx: 2048,
			}},
		},
		series: metrics.Series{
			Now: now,
			Table: metrics.Table{
				Times: []int64{1, 2},
				Avg: map[string][]*float64{
					metrics.HostCPU:                 {v(12.3456), nil},
					metrics.SandboxMem(busySession): {v(100), v(200)},
				},
				Max: map[string][]*float64{metrics.HostCPU: {v(50), nil}},
			},
			Sandboxes: []string{busySession},
			MemTotal:  16 << 30,
			MemLimits: map[string]uint64{busySession: 2 << 30},
			Events:    []metrics.Event{{At: now, SessionID: busySession, Kind: metrics.EventStarted}},
		},
	}
	service := system.New(event.New(8), func() time.Time { return now })
	m := monitoring{
		service: service, monitor: monitor, logger: zap.NewNop().Sugar(),
		projects: Projects{
			Manager: monitorProjects{{ID: busyProject, Name: "Busy app"}, {ID: idleProject, Name: "Idle app"}},
			// The idle session is older, so it would come first if it ran.
			Sessions: monitorSessions{
				{ID: idleSession, ProjectID: idleProject, Title: "Idle work"},
				{ID: busySession, ProjectID: busyProject, Title: "Busy work"},
			},
		},
	}
	r := chi.NewRouter()
	m.routes(r)
	return monitor, r
}

func get(t *testing.T, h http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func TestMonitoringPage(t *testing.T) {
	monitor, h := monitoringFixture(t)
	w := get(t, h, "/monitoring?range=1h")
	body := w.Body.String()
	if w.Code != http.StatusOK || monitor.touched != 1 {
		t.Fatalf("status %d, touched %d", w.Code, monitor.touched)
	}
	for _, want := range []string{
		`data-series-url="/web/monitoring/series?range=1h"`,
		`href="/web/monitoring?range=1h" aria-current="page"`,
		`Linux host · 16 GiB`,
		`42<span class="kpi-unit">%`,
		`<span class="kpi-unit">of 2 running`,
		`data-level="warning"`, // storage at 90%
		`Busy work`, `Busy app`, `Idle work`, `Idle app`, `Up 3 minutes`, `Not running`,
		`href="/web/projects/` + busyProject + `/sessions/` + busySession + `"`,
		`12 / 512`, `2.0 KiB/s`,
		`/web/assets/uplot.min.js`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	// The running sandbox is listed first and flagged near its memory limit.
	if strings.Index(body, "Busy work") > strings.Index(body, "Idle work") {
		t.Error("running sandbox is not listed first")
	}
	if !strings.Contains(body, `1.9 GiB`) || strings.Count(body, `class="level-flag"`) < 2 {
		t.Error("memory near the sandbox limit is not flagged")
	}
}

func TestMonitoringSummaryPartialSwapsTable(t *testing.T) {
	_, h := monitoringFixture(t)
	body := get(t, h, "/partials/monitoring").Body.String()
	if !strings.Contains(body, `id="monitor-summary"`) || !strings.Contains(body, `id="monitor-sandboxes" class="sandbox-table" hx-swap-oob="true"`) {
		t.Fatalf("partial = %s", body)
	}
}

func TestMonitoringSeries(t *testing.T) {
	monitor, h := monitoringFixture(t)
	w := get(t, h, "/monitoring/series?range=24h&after=5")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" || monitor.after != 5 {
		t.Fatalf("status %d, type %q, after %d", w.Code, w.Header().Get("Content-Type"), monitor.after)
	}
	var got struct {
		Range     string                `json:"range"`
		Live      bool                  `json:"live"`
		T         []int64               `json:"t"`
		Host      map[string][]*float64 `json:"host"`
		Sandboxes []struct {
			ID, Name string
			Slot     int
			Mem      []*float64
			MemLimit uint64
		} `json:"sandboxes"`
		Events []struct {
			Kind string `json:"kind"`
		} `json:"events"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Range != "24h" || got.Live || len(got.T) != 2 {
		t.Fatalf("response = %+v", got)
	}
	if cpu := got.Host["cpu"]; *cpu[0] != 12.35 || cpu[1] != nil || len(got.Host["user"]) != 2 || *got.Host["peak"][0] != 50 {
		t.Fatalf("host = %v", got.Host)
	}
	if len(got.Sandboxes) != 1 || got.Sandboxes[0].Name != "Busy work" || got.Sandboxes[0].Slot != 2 || got.Sandboxes[0].MemLimit != 2<<30 {
		t.Fatalf("sandboxes = %+v", got.Sandboxes)
	}
	if len(got.Events) != 1 || got.Events[0].Kind != "started" {
		t.Fatalf("events = %+v", got.Events)
	}

	live := get(t, h, "/monitoring/series").Body.String()
	if strings.Contains(live, `"peak"`) || !strings.Contains(live, `"range":"15m"`) {
		t.Fatalf("live response = %s", live)
	}
	if w := get(t, h, "/monitoring/series?after=x"); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid cursor status = %d", w.Code)
	}
}

func TestMonitoringWithoutCollector(t *testing.T) {
	m := monitoring{service: system.New(event.New(8), time.Now), logger: zap.NewNop().Sugar()}
	w := httptest.NewRecorder()
	m.page(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if body := w.Body.String(); !strings.Contains(body, "Metrics are not collected") || strings.Contains(body, "data-chart=") {
		t.Fatalf("page = %s", body)
	}
}

func TestMonitoringFormats(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{formatBytes(512), "512 B"},
		{formatBytes(1536), "1.5 KiB"},
		{formatBytes(16 << 30), "16 GiB"},
		{formatRate(-1), "0 B/s"},
		{formatNumber(9.96), "10.0"},
		{formatNumber(42.5), "43"},
		{formatUptime(59 * time.Second), "59s"},
		{formatUptime(3*time.Hour + 12*time.Minute), "3h 12m"},
		{formatUptime(50 * time.Hour), "2d 2h"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
	if m := meter(80); m.Level != "warning" {
		t.Errorf("meter(80) = %+v", m)
	}
	if m := meter(120); m.Percent != 100 || m.Level != "critical" {
		t.Errorf("meter(120) = %+v", m)
	}
}
