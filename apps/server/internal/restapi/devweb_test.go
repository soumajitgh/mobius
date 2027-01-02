package restapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"go.uber.org/zap"
)

func TestRouterDevWebProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "vite:"+r.URL.Path)
	}))
	defer upstream.Close()

	journal := event.New(8)
	status := system.New(journal, time.Now)
	router := Router(context.Background(), Services{
		Config:       config.Config{Production: false, DevWebURL: upstream.URL},
		Logger:       zap.NewNop().Sugar(),
		System:       status,
		Journal:      journal,
		SystemStream: NewSystemStream(journal),
	})

	// Root redirects to /web/.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/web/" {
		t.Fatalf("GET / = %d Location=%q, want 302 /web/", rec.Code, rec.Header().Get("Location"))
	}

	// /web and /web/* proxy to Vite.
	for _, path := range []string{"/web", "/web/", "/web/sessions/123"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "vite:"+path {
			t.Errorf("GET %s = %d %q, want 200 %q", path, rec.Code, rec.Body.String(), "vite:"+path)
		}
	}

	// API routes stay on Go.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/system/status", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status"`) {
		t.Errorf("GET /api/v1/system/status = %d %q", rec.Code, rec.Body.String())
	}

	// Unknown routes still return JSON 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/not-found", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Header().Get("Content-Type"), "application/problem+json") {
		t.Errorf("GET /not-found = %d %q, want 404 problem+json", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestRouterIgnoresDevWebProxyInProduction(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "vite")
	}))
	defer upstream.Close()

	journal := event.New(8)
	status := system.New(journal, time.Now)
	router := Router(context.Background(), Services{
		Config:       config.Config{Production: true, DevWebURL: upstream.URL},
		Logger:       zap.NewNop().Sugar(),
		System:       status,
		Journal:      journal,
		SystemStream: NewSystemStream(journal),
	})

	req := httptest.NewRequest(http.MethodGet, "https://mobius.example.com/web/", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("production GET /web/ = %d, want 404", rec.Code)
	}
}
