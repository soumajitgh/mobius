package restapi_test

import (
	"context"
	monitoringhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring/httpapi"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"go.uber.org/zap"
)

type stubMonitor struct {
	snap    monitoring.Snapshot
	series  monitoring.Series
	touched int
}

func (m *stubMonitor) Latest() monitoring.Snapshot { return m.snap }
func (m *stubMonitor) Query(r monitoring.Range, after int64) monitoring.Series {
	out := m.series
	out.Range = r
	if after > 0 {
		var times []int64
		var keep []int
		for i, t := range m.series.Table.Times {
			if t >= after {
				times = append(times, t)
				keep = append(keep, i)
			}
		}
		out.Table = monitoring.Table{
			Times: times,
			Avg:   map[string][]*float64{},
			Max:   map[string][]*float64{},
		}
		for k, col := range m.series.Table.Avg {
			filtered := make([]*float64, len(keep))
			for i, idx := range keep {
				filtered[i] = col[idx]
			}
			out.Table.Avg[k] = filtered
		}
	}
	return out
}
func (m *stubMonitor) Touch() { m.touched++ }

type stubProjects struct{ list []project.Project }

func (p stubProjects) List(context.Context) ([]project.Project, error) { return p.list, nil }

type stubSessions struct{ list []session.Session }

func (s stubSessions) List(context.Context, string) ([]session.Session, error) { return s.list, nil }

func f64(v float64) *float64 { return &v }

func TestMonitoringSummaryAndETag(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	journal := event.New(16)
	svc := system.New(journal, func() time.Time { return now })
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}

	mon := &stubMonitor{
		snap: monitoring.Snapshot{
			At: now,
			Host: &monitoring.Host{
				Source:    "macOS host",
				CPU:       42.345,
				User:      30.1,
				System:    10.2,
				Other:     2.0,
				Load1:     1.25,
				Load5:     1.1,
				Load15:    0.95,
				MemTotal:  16 << 30,
				MemUsed:   8 << 30,
				MemCache:  2 << 30,
				DiskTotal: 500 << 30,
				DiskUsed:  200 << 30,
			},
			Sandboxes: []monitoring.Sandbox{
				{
					SessionID:   "sess11111111",
					ProjectID:   "proj11111111",
					ContainerID: "ctr1",
					Status:      "Up 12 minutes",
					Warm:        true,
					CPU:         25.5,
					Cores:       0.51,
					CPULimit:    2.0,
					MemUsed:     512 << 20,
					MemLimit:    2 << 30,
					PIDs:        24,
					PIDLimit:    256,
					NetRx:       1024,
					NetTx:       2048,
				},
			},
		},
	}

	r := chi.NewRouter()
	r.Use(middleware.APISecurity)
	reads := restapi.NewSpec().Authenticated(r.With(middleware.ReadLimit()))
	monitoringhttp.MonitoringRoutes(
		reads,
		svc,
		mon,
		stubProjects{list: []project.Project{{ID: "proj11111111", Name: "mobius"}}},
		stubSessions{list: []session.Session{
			{ID: "sess11111111", ProjectID: "proj11111111", Title: "Fix auth"},
			{ID: "sess22222222", ProjectID: "proj11111111", Title: "Stopped session"},
		}},
		zap.NewNop().Sugar(),
	)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/summary", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected security header X-Frame-Options=DENY, got %q", rec.Header().Get("X-Frame-Options"))
	}
	etag := rec.Header().Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatalf("expected weak ETag header, got %q", etag)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("expected Cache-Control private, no-cache, got %q", cc)
	}

	var body monitoringhttp.MonitoringSummary
	if err := decodeData(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if !body.Available || !body.Sampled || body.Host == nil {
		t.Fatalf("expected available sampled host, got %+v", body)
	}
	if body.Host.CpuPercent != 42.35 {
		t.Fatalf("expected rounded cpu 42.35, got %v", body.Host.CpuPercent)
	}
	if body.RunningSandboxes != 1 || body.TotalSandboxes != 2 {
		t.Fatalf("expected 1 running / 2 total sandboxes, got %d / %d", body.RunningSandboxes, body.TotalSandboxes)
	}
	if body.Sandboxes[0].Name != "Fix auth" || !body.Sandboxes[0].Running {
		t.Fatalf("expected running sandbox first, got %+v", body.Sandboxes[0])
	}
	if body.Sandboxes[1].Name != "Stopped session" || body.Sandboxes[1].Running {
		t.Fatalf("expected stopped sandbox second, got %+v", body.Sandboxes[1])
	}

	// Conditional request with matching ETag returns 304 Not Modified.
	req304 := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/summary", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	r.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 for matching ETag, got %d", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Fatalf("expected empty body on 304, got %d bytes", rec304.Body.Len())
	}
}

func TestMonitoringSeriesDownsamplingAndValidation(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	journal := event.New(16)
	svc := system.New(journal, func() time.Time { return now })
	_ = svc.Start()

	const totalPoints = 100
	times := make([]int64, totalPoints)
	cpu := make([]*float64, totalPoints)
	mem := make([]*float64, totalPoints)
	for i := range totalPoints {
		times[i] = now.Add(time.Duration(i) * 2 * time.Second).UnixMilli()
		cpu[i] = f64(float64(i))
		mem[i] = f64(float64(i * 1024))
	}

	mon := &stubMonitor{
		series: monitoring.Series{
			Now:      now.Add(200 * time.Second),
			MemTotal: 16 << 30,
			Table: monitoring.Table{
				Times: times,
				Avg: map[string][]*float64{
					monitoring.HostCPU:     cpu,
					monitoring.HostMemUsed: mem,
				},
				Max: map[string][]*float64{
					monitoring.HostCPU: cpu,
				},
			},
		},
	}

	r := chi.NewRouter()
	monitoringhttp.MonitoringRoutes(restapi.NewSpec().Authenticated(r), svc, mon, nil, nil, zap.NewNop().Sugar())

	// Downsample 100 points to 20 points.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/series?range=15m&max_points=20", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var res monitoringhttp.MonitoringSeries
	if err := decodeData(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode series: %v", err)
	}
	if len(res.Timestamps) != 20 || len(res.Host.Cpu) != 20 {
		t.Fatalf("expected 20 downsampled points, got %d timestamps / %d cpu", len(res.Timestamps), len(res.Host.Cpu))
	}

	// Reject invalid range.
	reqBadRange := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/series?range=99y", nil)
	recBadRange := httptest.NewRecorder()
	r.ServeHTTP(recBadRange, reqBadRange)
	if recBadRange.Code != http.StatusBadRequest || !strings.Contains(recBadRange.Body.String(), `"range":"invalid"`) {
		t.Fatalf("expected 400 invalid_input range for invalid range, got %d %s", recBadRange.Code, recBadRange.Body.String())
	}

	// Reject out-of-bounds max_points.
	reqBadMax := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/series?max_points=5", nil)
	recBadMax := httptest.NewRecorder()
	r.ServeHTTP(recBadMax, reqBadMax)
	if recBadMax.Code != http.StatusBadRequest || !strings.Contains(recBadMax.Body.String(), `"max_points":"invalid"`) {
		t.Fatalf("expected 400 invalid_input max_points, got %d %s", recBadMax.Code, recBadMax.Body.String())
	}
}

func (m *stubMonitor) Session(string, time.Duration, int64) monitoring.SessionSeries {
	return monitoring.SessionSeries{}
}

func TestMonitoringAuthLifecycle(t *testing.T) {
	ctx := t.Context()
	log := zap.NewNop().Sugar()
	db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "mobius.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	mig, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mig.Up(ctx); err != nil {
		t.Fatal(err)
	}

	users := identity.New(identitysqlite.New(db.DB), make([]byte, 32), log)
	const email, password = "admin@example.org", "correct horse battery staple"
	if _, err := users.Bootstrap(ctx, identity.BootstrapInput{
		Name: "Admin User", Email: email, Password: password, Confirmation: password,
	}); err != nil {
		t.Fatal(err)
	}

	journal := event.New(16)
	svc := system.New(journal, time.Now)
	_ = svc.Start()
	mon := &stubMonitor{
		snap:   monitoring.Snapshot{At: time.Now(), Host: &monitoring.Host{Source: "test-host", CPU: 12}},
		series: monitoring.Series{Now: time.Now(), MemTotal: 8 << 30},
	}
	router := restapi.Router(ctx, restapi.Services{
		System:       svc,
		Journal:      journal,
		SystemStream: restapi.NewSystemStream(journal),
		Identity:     users,
		Monitor:      mon,
		Logger:       log,
	})

	do := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Unauthenticated requests are rejected with 401 + WWW-Authenticate.
	for _, path := range []string{"/api/v1/monitoring/summary", "/api/v1/monitoring/series"} {
		rec := do(http.MethodGet, path, "", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s without auth returned %d, want 401", path, rec.Code)
		}
		if !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), `Bearer realm="mobius"`) {
			t.Fatalf("%s missing WWW-Authenticate header: %q", path, rec.Header().Get("WWW-Authenticate"))
		}
	}

	// 2. Invalid/tampered token is rejected with error="invalid_token".
	bad := do(http.MethodGet, "/api/v1/monitoring/summary", "not-a-real-jwt", "")
	if bad.Code != http.StatusUnauthorized || !strings.Contains(bad.Header().Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Fatalf("tampered token returned %d with WWW-Authenticate=%q", bad.Code, bad.Header().Get("WWW-Authenticate"))
	}

	// 3. Valid sign-in grants access to monitoring endpoints.
	pair, err := users.Login(ctx, identity.LoginInput{Email: email, Password: password}, "mobius-mobile", "127.0.0.1", false)
	if err != nil {
		t.Fatal(err)
	}
	okSummary := do(http.MethodGet, "/api/v1/monitoring/summary", pair.Access, "")
	if okSummary.Code != http.StatusOK {
		t.Fatalf("authenticated summary returned %d: %s", okSummary.Code, okSummary.Body.String())
	}
	okSeries := do(http.MethodGet, "/api/v1/monitoring/series?range=15m&max_points=32", pair.Access, "")
	if okSeries.Code != http.StatusOK {
		t.Fatalf("authenticated series returned %d: %s", okSeries.Code, okSeries.Body.String())
	}

	// 4. Refresh rotation issues a fresh token pair that works.
	rotated, err := users.Refresh(ctx, pair.Refresh)
	if err != nil {
		t.Fatal(err)
	}
	afterRefresh := do(http.MethodGet, "/api/v1/monitoring/summary", rotated.Access, "")
	if afterRefresh.Code != http.StatusOK {
		t.Fatalf("post-refresh summary returned %d", afterRefresh.Code)
	}

	// 5. Logout revokes the session so the access token is immediately rejected.
	logoutRec := do(http.MethodPost, "/api/v1/auth/logout", rotated.Access, "")
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout returned %d, want 204", logoutRec.Code)
	}
	revokedRec := do(http.MethodGet, "/api/v1/monitoring/summary", rotated.Access, "")
	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token returned %d, want 401", revokedRec.Code)
	}
}
