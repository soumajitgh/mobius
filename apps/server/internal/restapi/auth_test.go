package restapi_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDevicesAndPairingCodeAPI(t *testing.T) {
	f := newProjectFixture(t)

	listRec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/auth/sessions", f.token, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/auth/sessions got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed identityhttp.DeviceList
	if err := decodeData(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Devices) != 1 || !listed.Devices[0].Current {
		t.Fatalf("unexpected devices: %+v", listed.Devices)
	}
	deviceID := listed.Devices[0].Id.String()

	if rec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/auth/sessions?filter", f.token, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/v1/auth/sessions?filter got %d: %s", rec.Code, rec.Body.String())
	}

	renameRec := doAuthedJSON(t, f.router, http.MethodPatch, "/api/v1/auth/sessions/"+deviceID, f.token, map[string]string{"name": "Work MacBook"})
	if renameRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/v1/auth/sessions/%s got %d: %s", deviceID, renameRec.Code, renameRec.Body.String())
	}
	var renamed identityhttp.Device
	if err := decodeData(renameRec.Body.Bytes(), &renamed); err != nil {
		t.Fatal(err)
	}
	if renamed.Name != "Work MacBook" || !renamed.CustomName {
		t.Fatalf("unexpected renamed device: %+v", renamed)
	}

	pairRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/pairing/code", f.token, map[string]bool{"rotate": true})
	if pairRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/auth/pairing/code got %d: %s", pairRec.Code, pairRec.Body.String())
	}
	var paired identityhttp.PairingCodeResponse
	if err := decodeData(pairRec.Body.Bytes(), &paired); err != nil {
		t.Fatal(err)
	}
	if paired.Code == "" || paired.PairUri == "" || paired.ServerUrl == "" {
		t.Fatalf("incomplete pairing code response: %+v", paired)
	}
	exchange := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/pairing/exchange", "", map[string]string{"code": paired.Code})
	if exchange.Code != http.StatusOK {
		t.Fatalf("exchange got %d: %s", exchange.Code, exchange.Body.String())
	}
	var tokens identityhttp.TokenPair
	if err := decodeData(exchange.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}
	revoke := doAuthedJSON(t, f.router, http.MethodDelete, "/api/v1/auth/sessions/"+deviceID, tokens.AccessToken, nil)
	if revoke.Code != http.StatusNoContent {
		t.Fatalf("revoke got %d: %s", revoke.Code, revoke.Body.String())
	}
	if rec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/account", f.token, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session got %d", rec.Code)
	}
	if rec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/logout", tokens.AccessToken, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("logout got %d", rec.Code)
	}
	if rec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/refresh", "", map[string]string{"refresh_token": tokens.RefreshToken}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("refresh after logout got %d", rec.Code)
	}
}

func TestPasswordRecoveryAPI(t *testing.T) {
	f := newProjectFixture(t)

	// Remote plain HTTP must be rejected with 403 https_required.
	badReq := httptest.NewRequest(http.MethodPost, "http://mobius.example.com/api/v1/auth/recovery/verify", bytes.NewBufferString(`{"secret_token":"nope"}`))
	badReq.RemoteAddr = "203.0.113.10:50000"
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	f.router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("insecure recovery verify got %d, want 403", badRec.Code)
	}

	// Wrong secret on localhost gets 401.
	wrongRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/recovery/verify", "", map[string]string{"secret_token": "wrong"})
	if wrongRec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong secret got %d, want 401", wrongRec.Code)
	}

	// Valid secret issues a ticket and resets the password.
	secret := base64.StdEncoding.EncodeToString(make([]byte, 32))
	okRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/recovery/verify", "", map[string]string{"secret_token": secret})
	if okRec.Code != http.StatusOK {
		t.Fatalf("valid secret got %d: %s", okRec.Code, okRec.Body.String())
	}
	var ticket identityhttp.RecoveryTicket
	if err := decodeData(okRec.Body.Bytes(), &ticket); err != nil {
		t.Fatal(err)
	}
	if ticket.RecoveryToken == "" || ticket.ExpiresIn <= 0 {
		t.Fatalf("unexpected recovery ticket: %+v", ticket)
	}

	resetRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/recovery/reset", "", map[string]string{
		"recovery_token":        ticket.RecoveryToken,
		"password":              "new-secure-password-123",
		"password_confirmation": "new-secure-password-123",
	})
	if resetRec.Code != http.StatusNoContent {
		t.Fatalf("reset password got %d: %s", resetRec.Code, resetRec.Body.String())
	}
}

func TestSignInWebPlatformHeaderClassifiesWebDevice(t *testing.T) {
	f := newProjectFixture(t)

	body, err := json.Marshal(map[string]string{
		"email":    "admin@example.org",
		"password": "correct horse battery staple",
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/auth/login", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:43210"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Client-Platform", "web")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/auth/login got %d: %s", rec.Code, rec.Body.String())
	}
	var tokens identityhttp.TokenPair
	if err := decodeData(rec.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}

	listRec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/auth/sessions?filter=web", tokens.AccessToken, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/auth/sessions?filter=web got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed identityhttp.DeviceList
	if err := decodeData(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	var foundCurrent bool
	for _, dev := range listed.Devices {
		if dev.Current && dev.Kind == identityhttp.DeviceKindWeb {
			foundCurrent = true
			break
		}
	}
	if !foundCurrent {
		t.Fatalf("expected current session to be classified as web device, got %+v", listed.Devices)
	}
}

func TestPasswordChangeRevokesSession(t *testing.T) {
	f := newProjectFixture(t)
	body := map[string]string{"password": "new-secure-password-123"}
	for _, step := range []struct {
		method, path, token string
		body                any
		want                int
	}{
		{"PATCH", "/account", f.token, body, 400},
		{"PUT", "/auth/password", "", body, 401},
		{"PUT", "/auth/password", f.token, map[string]string{"password": "short"}, 400},
		{"PUT", "/auth/password", f.token, body, 204},
		{"GET", "/account", f.token, nil, 401},
		{"POST", "/auth/login", "", map[string]string{"email": "admin@example.org", "password": body["password"]}, 200},
	} {
		rec := doAuthedJSON(t, f.router, step.method, "/api/v1"+step.path, step.token, step.body)
		if rec.Code != step.want {
			t.Fatalf("%s %s got %d, want %d: %s", step.method, step.path, rec.Code, step.want, rec.Body.String())
		}
	}
}

func TestLegacyIdentityRoutesRemoved(t *testing.T) {
	f := newProjectFixture(t)
	for _, route := range []struct{ method, path string }{
		{"GET", "/onboarding/status"}, {"POST", "/onboarding"}, {"GET", "/onboarding/state"}, {"POST", "/onboarding/complete"},
		{"POST", "/auth/signin"}, {"POST", "/auth/pair"}, {"POST", "/auth/pairing-code"}, {"GET", "/devices"},
		{"PATCH", "/devices/" + f.owner.String()}, {"DELETE", "/devices/" + f.owner.String()},
	} {
		rec := doAuthedJSON(t, f.router, route.method, "/api/v1"+route.path, f.token, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s got %d", route.method, route.path, rec.Code)
		}
	}
}
