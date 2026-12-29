package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	"github.com/soumajitgh/mobius/server/internal/platform/database"
	"github.com/soumajitgh/mobius/server/internal/platform/event"
	"github.com/soumajitgh/mobius/server/internal/transport/web"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

func setupDevicesTest(t *testing.T) (http.Handler, *identity.Service, []*http.Cookie, identity.Principal) {
	t.Helper()
	ctx := context.Background()
	db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "devices.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Pool.Close() })

	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}

	log := zap.NewNop().Sugar()
	ids := identity.New(identitysqlite.New(db.DB), make([]byte, 32), log)
	if _, err := ids.Bootstrap(ctx, identity.BootstrapInput{
		Name:         "Ada Lovelace",
		Email:        "ada@example.com",
		Password:     "a sufficiently long passphrase",
		Confirmation: "a sufficiently long passphrase",
	}); err != nil {
		t.Fatal(err)
	}
	if err := ids.CompleteOnboarding(ctx); err != nil {
		t.Fatal(err)
	}

	journal := event.New(16)
	svc := system.New(journal, time.Now)
	r := chi.NewRouter()
	r.Mount("/web", web.Routes(ctx, svc, ids, nil, nil, web.Projects{}, nil, func(next http.Handler) http.Handler {
		return next
	}, log))
	handler := r

	// Sign in via web form to obtain browser cookies.
	form := url.Values{
		"email":    {"ada@example.com"},
		"password": {"a sufficiently long passphrase"},
	}
	req := httptest.NewRequest(http.MethodPost, "http://example.org/web/signin", strings.NewReader(form.Encode()))
	req.Header.Set("Origin", "http://example.org")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("signin returned %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	var access string
	for _, c := range cookies {
		if c.Name == "mobius_access" {
			access = c.Value
		}
	}
	principal, err := ids.Authenticate(ctx, access)
	if err != nil {
		t.Fatalf("authenticate browser cookie: %v", err)
	}
	return handler, ids, cookies, principal
}

func webReq(handler http.Handler, method, path string, form url.Values, cookies []*http.Cookie, hx bool) *httptest.ResponseRecorder {
	var body string
	if form != nil {
		body = form.Encode()
	}
	req := httptest.NewRequest(method, "http://example.org"+path, strings.NewReader(body))
	req.Header.Set("Origin", "http://example.org")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if hx {
		req.Header.Set("HX-Request", "true")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestDevicesPageLifecycle(t *testing.T) {
	handler, ids, cookies, webPrincipal := setupDevicesTest(t)
	ctx := context.Background()

	// Pair a mobile device using a pairing code issued by the web session.
	code, err := ids.IssuePairingCode(webPrincipal, false)
	if err != nil {
		t.Fatalf("IssuePairingCode: %v", err)
	}
	mobilePair, err := ids.RedeemPairingCode(ctx, code.Code, "Mobius/1.0 (iPhone; iOS 18.0)", "192.168.1.42")
	if err != nil {
		t.Fatalf("RedeemPairingCode: %v", err)
	}
	mobilePrincipal, err := ids.Authenticate(ctx, mobilePair.Access)
	if err != nil {
		t.Fatalf("Authenticate mobile: %v", err)
	}

	ids.RecordDeviceModel(ctx, mobilePrincipal.Session, "iPhone 16 Pro")

	// Simulate live API activity and an active stream on the mobile device.
	ids.RecordActivity(ctx, mobilePrincipal.Session, "192.168.1.42", "GET /api/v1/sessions")
	stopStream := ids.TrackStream(mobilePrincipal.Session)
	defer stopStream()

	// 1. Devices page renders sidebar link, device cards and live telemetry.
	rec := webReq(handler, http.MethodGet, "/web/devices", nil, cookies, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /web/devices returned %d", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		`href="/web/devices"`,
		`This device`,
		`title="iPhone 16 Pro"`,
		`class="admin-header-actions"><a class="btn"`,
		`data-dialog-open="pair-dialog"`,
		`data-dialog-open="device-` + mobilePrincipal.Session.String() + `"`,
		`title="Connections" aria-current="page"`,
		`class="device-grid"`,
		`class="device-mockup" data-kind="mobile"`,
		`class="device-mockup" data-kind="web"`,
		`Pair a device`,
		`Chrome on macOS`,
		`192.168.1.42`,
		`GET /api/v1/sessions`,
		`Live stream`,
		mobilePrincipal.Session.String(),
		webPrincipal.Session.String(),
	} {
		if !strings.Contains(html, want) {
			t.Errorf("GET /web/devices missing %q", want)
		}
	}

	// 2. Filter=mobile hides web session card.
	rec = webReq(handler, http.MethodGet, "/web/devices?filter=mobile", nil, cookies, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /web/devices?filter=mobile returned %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), mobilePrincipal.Session.String()) {
		t.Error("expected mobile device in mobile filter")
	}
	if strings.Contains(rec.Body.String(), `data-device-id="`+webPrincipal.Session.String()+`"`) {
		t.Error("did not expect web device in mobile filter")
	}

	// 3. HTMX partial endpoint works.
	rec = webReq(handler, http.MethodGet, "/web/partials/devices", nil, cookies, true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="devices-content"`) {
		t.Fatalf("GET /web/partials/devices returned %d", rec.Code)
	}

	// 4. Rename mobile device via HTMX.
	rec = webReq(handler, http.MethodPost, "/web/devices/"+mobilePrincipal.Session.String()+"/rename", url.Values{
		"name":   {"Ada's iPhone 16"},
		"filter": {"all"},
	}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename returned %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Ada&#39;s iPhone 16") && !strings.Contains(rec.Body.String(), "Ada's iPhone 16") {
		t.Errorf("expected renamed device in HTMX response, got: %s", rec.Body.String())
	}

	// 5. Reject overlong device name with 422.
	rec = webReq(handler, http.MethodPost, "/web/devices/"+mobilePrincipal.Session.String()+"/rename", url.Values{
		"name": {strings.Repeat("a", 81)},
	}, cookies, true)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for overlong device name, got %d", rec.Code)
	}

	// 6. Unpair mobile device revokes its session immediately.
	rec = webReq(handler, http.MethodPost, "/web/devices/"+mobilePrincipal.Session.String()+"/unpair", url.Values{
		"filter": {"all"},
	}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("unpair mobile returned %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `data-device-id="`+mobilePrincipal.Session.String()+`"`) {
		t.Error("unpaired mobile device still present in HTML")
	}
	if _, err := ids.Authenticate(ctx, mobilePair.Access); err == nil {
		t.Fatal("expected unpaired mobile access token to be rejected")
	}

	// 7. Unpairing current web session clears cookies and redirects via HX-Redirect.
	rec = webReq(handler, http.MethodPost, "/web/devices/"+webPrincipal.Session.String()+"/unpair", url.Values{
		"filter": {"all"},
	}, cookies, true)
	if rec.Code != http.StatusNoContent || rec.Header().Get("HX-Redirect") != "/web/signin" {
		t.Fatalf("self-unpair returned status=%d HX-Redirect=%q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	if _, err := ids.Authenticate(ctx, cookies[0].Value); err == nil {
		t.Fatal("expected self-unpaired web session to be rejected")
	}
}

func TestInlinePairing(t *testing.T) {
	handler, ids, cookies, principal := setupDevicesTest(t)
	current := func() string {
		t.Helper()
		code, err := ids.IssuePairingCode(principal, false)
		if err != nil {
			t.Fatal(err)
		}
		return code.Code
	}
	code := current()
	for _, path := range []string{"/web/", "/web/devices"} {
		rec := webReq(handler, http.MethodGet, path, nil, cookies, false)
		sidebar, content, ok := strings.Cut(rec.Body.String(), "</aside>")
		if !ok || strings.Contains(sidebar, "admin-pair-store") || strings.Contains(sidebar, code) || strings.Contains(sidebar, "admin-pair-qr-svg") {
			t.Errorf("%s: unexpected sidebar pairing content", path)
		}
		for _, badge := range []string{`href="#app-store"`, `href="#google-play"`} {
			if strings.Contains(content, badge) != (path == "/web/") {
				t.Errorf("%s: expected %s only on the dashboard", path, badge)
			}
		}
		if rec.Code != 200 || strings.Count(content, "admin-pair-qr-svg") != 1 || !strings.Contains(content, code) || !strings.Contains(content, `hx-target="#device-pairing"`) {
			t.Errorf("%s: missing inline pairing", path)
		}
	}
	for _, path := range []string{"/web/monitoring", "/web/partials/dashboard", "/web/partials/devices"} {
		rec := webReq(handler, http.MethodGet, path, nil, cookies, false)
		if rec.Code != 200 || strings.Contains(rec.Body.String(), code) || strings.Contains(rec.Body.String(), "admin-pair-qr-svg") {
			t.Errorf("%s: expected successful response without pairing data", path)
		}
	}
	rec := webReq(handler, http.MethodPost, "/web/pairing/refresh", url.Values{"page": {"devices"}}, cookies, true)
	replacement := current()
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || replacement == code || !strings.Contains(rec.Body.String(), replacement) || !strings.Contains(rec.Body.String(), `id="device-pairing"`) {
		t.Fatal("refresh did not return a new pairing panel")
	}
	if _, err := ids.RedeemPairingCode(t.Context(), code, "Mobius", "127.0.0.1"); err == nil {
		t.Fatal("old pairing code still works")
	}
	if _, err := ids.RedeemPairingCode(t.Context(), replacement, "Mobius", "127.0.0.1"); err != nil {
		t.Fatalf("redeem refreshed code: %v", err)
	}
	rec = webReq(handler, http.MethodPost, "/web/pairing/refresh", url.Values{"page": {"devices"}}, cookies, false)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/web/devices" {
		t.Fatal("refresh should return to devices without HTMX")
	}
}
