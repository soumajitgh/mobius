package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/platform/config"
)

func TestGuards(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		for _, origin := range []string{"", "https://foreign.test", "https://example.test"} {
			r := httptest.NewRequest(method, "https://example.test/web/logout", nil)
			r.Header.Set("Origin", origin)
			w := httptest.NewRecorder()
			CSRF(next).ServeHTTP(w, r)
			if (w.Code == http.StatusNoContent) != (origin == "https://example.test") {
				t.Fatalf("method=%s origin=%q got %d", method, origin, w.Code)
			}
		}
	}

	r := httptest.NewRequest(http.MethodPost, "https://example.test/web/logout", nil)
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
