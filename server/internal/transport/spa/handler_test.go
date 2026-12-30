package spa_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/soumajitgh/mobius/server/internal/transport/spa"
)

func TestSPAHandlerServingAndFallback(t *testing.T) {
	dist := fstest.MapFS{
		"index.html":          {Data: []byte("<!doctype html><div id='root'></div>")},
		"favicon.svg":         {Data: []byte("<svg></svg>")},
		"assets/main-1234.js": {Data: []byte("console.log('ok')")},
	}
	h := spa.NewHandler(dist)

	// Root serves index.html with no-store and CSP headers.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "id='root'") {
		t.Fatalf("GET / got %d body=%q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control=no-store for index.html, got %q", cc)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self' ws: wss:") {
		t.Fatalf("unexpected CSP header: %q", csp)
	}

	// Client-side SPA route falls back to index.html.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/projects/abc/sessions/def", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "id='root'") {
		t.Fatalf("GET SPA route got %d", rec.Code)
	}

	// Hashed asset serves with immutable cache control.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/main-1234.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("GET hashed asset got %d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}

	// Missing asset with extension returns 404 (not index.html).
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET missing asset got %d, want 404", rec.Code)
	}
}

func TestLegacyWebRedirect(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"/web", "/"},
		{"/web/", "/"},
		{"/web/settings", "/settings"},
		{"/web/projects?view=projects&q=test", "/projects?view=projects&q=test"},
	} {
		rec := httptest.NewRecorder()
		spa.LegacyWebRedirect(rec, httptest.NewRequest(http.MethodGet, tc.in, nil))
		if rec.Code != http.StatusPermanentRedirect {
			t.Fatalf("%s got status %d, want 308", tc.in, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != tc.want {
			t.Fatalf("%s got Location=%q, want %q", tc.in, got, tc.want)
		}
	}
}
