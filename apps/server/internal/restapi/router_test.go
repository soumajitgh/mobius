package restapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/webui"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gopkg.in/yaml.v3"
)

func TestRouterLogsReadableDevRequests(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	logger := zap.New(core).Sugar()
	journal := event.New(16)
	svc := system.New(journal, time.Now)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	router := Router(t.Context(), Services{
		System:       svc,
		Journal:      journal,
		SystemStream: NewSystemStream(journal),
		Config:       config.Config{Production: false},
		Logger:       logger,
	})

	for _, path := range []string{"/healthz", "/api/v1/does-not-exist"} {
		req := httptest.NewRequest(http.MethodGet, "http://example.org"+path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
	}

	entries := logs.All()
	if len(entries) != 2 {
		t.Fatalf("expected 2 log entries, got %d", len(entries))
	}
	if entries[0].Level != zapcore.InfoLevel || !strings.Contains(entries[0].Message, "GET  /healthz") || !strings.Contains(entries[0].Message, " 200 ") {
		t.Fatalf("unexpected 200 entry: level=%v msg=%q", entries[0].Level, entries[0].Message)
	}
	if entries[1].Level != zapcore.WarnLevel || !strings.Contains(entries[1].Message, "GET  /api/v1/does-not-exist") || !strings.Contains(entries[1].Message, " 404 ") {
		t.Fatalf("unexpected 404 entry: level=%v msg=%q", entries[1].Level, entries[1].Message)
	}
}

func TestRouterWithoutWebAndHandlesCORS(t *testing.T) {
	journal := event.New(16)
	svc := system.New(journal, time.Now)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Production:  true,
		Proxy:       netip.MustParsePrefix("127.0.0.1/32"),
		CORSOrigins: []string{"https://app.example.org"},
	}
	router := Router(t.Context(), Services{
		System:       svc,
		Journal:      journal,
		SystemStream: NewSystemStream(journal),
		Config:       cfg,
		Logger:       zap.NewNop().Sugar(),
	})

	// Builds without the embedded dashboard answer JSON 404 Problem Details.
	for _, path := range []string{"/", "/web", "/web/settings"} {
		req := httptest.NewRequest(http.MethodGet, "http://api.example.org"+path, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("X-Forwarded-Proto", "https")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s got %d, want 404", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/problem+json") {
			t.Fatalf("GET %s Content-Type = %q, want problem+json", path, ct)
		}
	}

	// Preflight from configured CORS origin succeeds with 204.
	pre := httptest.NewRequest(http.MethodOptions, "http://api.example.org/api/v1/system/status", nil)
	pre.RemoteAddr = "127.0.0.1:12345"
	pre.Header.Set("X-Forwarded-Proto", "https")
	pre.Header.Set("Origin", "https://app.example.org")
	pre.Header.Set("Access-Control-Request-Method", "GET")
	preRec := httptest.NewRecorder()
	router.ServeHTTP(preRec, pre)
	if preRec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS preflight got %d, want 204", preRec.Code)
	}
	if got := preRec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.org" {
		t.Fatalf("Access-Control-Allow-Origin = %q", got)
	}
}

func TestWebRoutes(t *testing.T) {
	r := chi.NewRouter()
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		httpkit.WriteProblem(w, http.StatusNotFound, "not_found")
	})
	webRoutes(r, webui.NewDashboard(fstest.MapFS{
		"index.html":     {Data: []byte("<div id='root'></div>")},
		"assets/main.js": {Data: []byte("console.log('ok')")},
	}))
	get := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	if rec := get(http.MethodGet, "/"); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/web" {
		t.Errorf("GET / = %d to %q, want a redirect to /web", rec.Code, rec.Header().Get("Location"))
	}
	for _, path := range []string{"/web", "/web/", "/web/settings/git", "/web/assets/main.js"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if rec := get(method, path); rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
				t.Errorf("%s %s = %d encoding %q, want 200 gzip", method, path, rec.Code, rec.Header().Get("Content-Encoding"))
			}
		}
	}
	for _, path := range []string{"/settings", "/website", "/api/v1/missing", "/editor/missing"} {
		if rec := get(http.MethodGet, path); rec.Code != http.StatusNotFound || !strings.Contains(rec.Header().Get("Content-Type"), "application/problem+json") {
			t.Errorf("GET %s = %d %q, want a JSON 404", path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	if rec := get(http.MethodPost, "/web/settings"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /web/settings = %d, want 405", rec.Code)
	}
}

func TestRouterLogsProductionFormat(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	logger := zap.New(core).Sugar()
	journal := event.New(16)
	svc := system.New(journal, time.Now)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Production: true, Proxy: netip.MustParsePrefix("127.0.0.1/32")}
	router := Router(t.Context(), Services{
		System:       svc,
		Journal:      journal,
		SystemStream: NewSystemStream(journal),
		Config:       cfg,
		Logger:       logger,
	})

	req := httptest.NewRequest(http.MethodGet, "http://example.org/healthz", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("expected 1 log entry, got %d", len(entries))
	}
	msg := entries[0].Message
	if !strings.HasPrefix(msg, "HTTP request request_id=") || !strings.Contains(msg, `method="GET" route="/healthz" status=200`) {
		t.Fatalf("unexpected production HTTP log: %q", msg)
	}
}

type contractSessionStub struct{}

func (contractSessionStub) Create(context.Context, session.CreateRequest) (*session.Session, error) {
	return nil, session.ErrNotFound
}
func (contractSessionStub) Start(context.Context, string) error { return nil }
func (contractSessionStub) Get(context.Context, string) (*session.Session, error) {
	return nil, session.ErrNotFound
}
func (contractSessionStub) List(context.Context, string) ([]session.Session, error) { return nil, nil }
func (contractSessionStub) Delete(context.Context, string) error                    { return nil }
func (contractSessionStub) GetTask(context.Context, uuid.UUID, string) (session.Task, error) {
	return session.Task{}, session.ErrNotFound
}
func (contractSessionStub) TaskPage(context.Context, uuid.UUID, string, string, int64, int) ([]session.Task, int64, error) {
	return nil, 0, nil
}
func (contractSessionStub) QueueStatus(context.Context, uuid.UUID) (session.TaskBoard, error) {
	return session.TaskBoard{}, nil
}
func (contractSessionStub) TaskMode(context.Context, uuid.UUID) (string, error) { return "auto", nil }
func (contractSessionStub) EnqueueTask(context.Context, uuid.UUID, string, string, string) (session.Task, error) {
	return session.Task{}, nil
}
func (contractSessionStub) CancelTask(context.Context, uuid.UUID, string) error  { return nil }
func (contractSessionStub) SetTaskMode(context.Context, uuid.UUID, string) error { return nil }

// TestRouterMatchesOpenAPIContract guarantees 1:1 parity between the registered
// Chi routes and packages/api/openapi.yaml (plus the 3 documented WebSockets).
func TestRouterMatchesOpenAPIContract(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := database.OpenSQLite(ctx, filepath.Join(dir, "mobius.db"))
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
	log := zap.NewNop().Sugar()
	key := make([]byte, 32)
	idSvc := identity.New(identitysqlite.New(db.DB), key, log)
	llmStore, err := filestore.New(filepath.Join(dir, "llm.json"), key)
	if err != nil {
		t.Fatal(err)
	}
	llmSvc := llm.NewService(llmStore, nil, nil)
	gitSvc, err := gitprovider.New(db.DB, key, gitprovider.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	projMgr, err := project.New(ctx, db.DB, filepath.Join(dir, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	journal := event.New(16)
	sysSvc := system.New(journal, time.Now)
	_ = sysSvc.Start()

	handler := Router(ctx, Services{
		System:       sysSvc,
		Journal:      journal,
		SystemStream: NewSystemStream(journal),
		Identity:     idSvc,
		LLM:          llmSvc,
		Git:          gitSvc,
		Projects:     projMgr,
		Sessions:     contractSessionStub{},
		Logger:       log,
	})
	routes, ok := handler.(chi.Routes)
	if !ok {
		t.Fatalf("expected chi.Routes, got %T", handler)
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{
		"GET /api/v1/system/stream":                       true,
		"GET /api/v1/sessions/{sessionId}/stream":         true,
		"GET /api/v1/sessions/{sessionId}/browser/stream": true,
	}
	for path, methods := range spec.Paths {
		for method := range methods {
			m := strings.ToUpper(method)
			switch m {
			case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				want[m+" "+path] = true
			}
		}
	}

	got := map[string]bool{}
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if route == "/healthz" || route == "/readyz" || strings.HasPrefix(route, "/api/") {
			got[method+" "+route] = true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	for key := range want {
		if !got[key] {
			t.Errorf("route in OpenAPI contract is missing from router: %s", key)
		}
	}
	for key := range got {
		if !want[key] {
			t.Errorf("registered router route is missing from OpenAPI contract: %s", key)
		}
	}

	// Verify 405 Method Not Allowed advertises all registered methods (not just GET/HEAD).
	req := httptest.NewRequest(http.MethodDelete, "http://example.org/api/v1/account", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE /api/v1/account got %d, want 405", rec.Code)
	}
	allow := strings.Join(rec.Header().Values("Allow"), ", ")
	if !strings.Contains(allow, "GET") || !strings.Contains(allow, "PATCH") {
		t.Fatalf("Allow header = %q, want GET and PATCH", allow)
	}
}
