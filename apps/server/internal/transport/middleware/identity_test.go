package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/config"
)

func TestGuards(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })

	r := httptest.NewRequest(http.MethodPost, "https://example.test/api/v1/auth/logout", nil)
	w := httptest.NewRecorder()
	Role("admin")(next).ServeHTTP(w, With(r, identity.Principal{User: identity.Account{Role: "user"}}))
	if w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}

	h := AuthLimit()(next)
	for range 11 {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
	}
	if w.Code != http.StatusTooManyRequests {
		t.Fatal(w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header on rate limit")
	}

	wh := WriteLimit()(next)
	for range 21 {
		w = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "https://example.test/api/v1/projects/abc", nil)
		wh.ServeHTTP(w, req)
	}
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected WriteLimit to throttle PATCH, got %d", w.Code)
	}
}

func TestTransportProxyAndSameOrigin(t *testing.T) {
	cfg := config.Config{
		Production: true,
		Proxy:      netip.MustParsePrefix("10.0.0.0/8"),
	}
	var gotIP string
	var gotSecure bool
	var gotSameOrigin bool
	handler := Transport(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotIP = IP(r)
		gotSecure = Secure(r)
		gotSameOrigin = SameOrigin(r)
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodGet, "http://mobius.example.com/api/v1/system/stream", nil)
	req.RemoteAddr = "10.0.0.5:43210"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "203.0.113.42, 10.0.0.5")
	req.Header.Set("Origin", "https://mobius.example.com")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("proxied HTTPS request got %d", w.Code)
	}
	if !gotSecure {
		t.Fatal("expected Secure(r) to be true behind trusted proxy")
	}
	if !gotSameOrigin {
		t.Fatal("expected SameOrigin(r) to accept https origin behind TLS-terminating proxy")
	}
	if gotIP != "203.0.113.42" {
		t.Fatalf("IP(r) = %q, want 203.0.113.42", gotIP)
	}

	// Untrusted peer cannot spoof X-Forwarded-Proto or X-Forwarded-For.
	untrusted := httptest.NewRequest(http.MethodGet, "http://mobius.example.com/api/v1/system/status", nil)
	untrusted.RemoteAddr = "198.51.100.7:12345"
	untrusted.Header.Set("X-Forwarded-Proto", "https")
	untrusted.Header.Set("X-Forwarded-For", "1.2.3.4")
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, untrusted)
	if w2.Code != http.StatusForbidden {
		t.Fatalf("untrusted proxy HTTPS spoof got %d, want 403", w2.Code)
	}
}

func TestCORSAndOriginAllowed(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	prodCfg := config.Config{
		Production:  true,
		CORSOrigins: []string{"https://app.example.com"},
	}

	// Configured origin preflight succeeds with 204 and CORS headers.
	pre := httptest.NewRequest(http.MethodOptions, "https://api.example.com/api/v1/sessions", nil)
	pre.Header.Set("Origin", "https://app.example.com")
	pre.Header.Set("Access-Control-Request-Method", "POST")
	rec := httptest.NewRecorder()
	CORS(prodCfg)(next).ServeHTTP(rec, pre)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("allowed preflight got %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Fatalf("Access-Control-Allow-Origin = %q", got)
	}

	// Unlisted origin preflight is rejected with 403.
	badPre := httptest.NewRequest(http.MethodOptions, "https://api.example.com/api/v1/sessions", nil)
	badPre.Header.Set("Origin", "https://evil.example.com")
	badPre.Header.Set("Access-Control-Request-Method", "POST")
	rec2 := httptest.NewRecorder()
	CORS(prodCfg)(next).ServeHTTP(rec2, badPre)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("disallowed preflight got %d, want 403", rec2.Code)
	}
	if got := rec2.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("disallowed origin unexpectedly received ACAO=%q", got)
	}

	// Localhost is rejected in production unless explicitly configured.
	prodLocal := httptest.NewRequest(http.MethodGet, "https://api.example.com/api/v1/system/stream", nil)
	prodLocal.Header.Set("Origin", "http://localhost:5173")
	if OriginAllowed(prodLocal, prodCfg) {
		t.Fatal("production should reject unconfigured localhost origin")
	}

	// Localhost and 127.0.0.1 are automatically allowed in development mode.
	devCfg := config.Config{Production: false}
	for _, origin := range []string{"http://localhost:5173", "http://127.0.0.1:4173", "http://[::1]:5173"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/v1/system/stream", nil)
		req.Header.Set("Origin", origin)
		if !OriginAllowed(req, devCfg) {
			t.Errorf("development should allow loopback origin %q", origin)
		}
	}

	// Foreign origin is still rejected in development unless listed.
	devForeign := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/v1/system/stream", nil)
	devForeign.Header.Set("Origin", "https://evil.example.com")
	if OriginAllowed(devForeign, devCfg) {
		t.Fatal("development should reject unconfigured non-loopback origin")
	}
}
