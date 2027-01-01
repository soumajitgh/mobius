package restapi_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
)

func TestOnboardingStateAndCompletion(t *testing.T) {
	f := newProjectFixture(t)

	rec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/onboarding/state", f.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/onboarding/state got %d: %s", rec.Code, rec.Body.String())
	}
	var state restapi.OnboardingState
	if err := json.NewDecoder(rec.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	if !state.Initialized {
		t.Fatalf("expected initialized=true, got %+v", state)
	}
	if len(state.GitProviders) == 0 || len(state.LlmProviders) == 0 {
		t.Fatalf("expected provider catalogs, got git=%d llm=%d", len(state.GitProviders), len(state.LlmProviders))
	}

	completeRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/onboarding/complete", f.token, nil)
	if completeRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/onboarding/complete got %d: %s", completeRec.Code, completeRec.Body.String())
	}
	var after restapi.OnboardingState
	if err := json.NewDecoder(completeRec.Body).Decode(&after); err != nil {
		t.Fatal(err)
	}
	if !after.Completed || after.CurrentStep != restapi.OnboardingStateCurrentStepDone {
		t.Fatalf("expected completed=true step=done, got %+v", after)
	}
}

func TestDevicesAndPairingCodeAPI(t *testing.T) {
	f := newProjectFixture(t)

	listRec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/devices", f.token, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/devices got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed restapi.DeviceList
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Devices) != 1 || !listed.Devices[0].Current {
		t.Fatalf("unexpected devices: %+v", listed.Devices)
	}
	deviceID := listed.Devices[0].Id.String()

	if rec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/devices?filter", f.token, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/devices?filter got %d: %s", rec.Code, rec.Body.String())
	}

	renameRec := doAuthedJSON(t, f.router, http.MethodPatch, "/api/v1/devices/"+deviceID, f.token, map[string]string{"name": "Work MacBook"})
	if renameRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/v1/devices/%s got %d: %s", deviceID, renameRec.Code, renameRec.Body.String())
	}
	var renamed restapi.Device
	if err := json.NewDecoder(renameRec.Body).Decode(&renamed); err != nil {
		t.Fatal(err)
	}
	if renamed.Name != "Work MacBook" || !renamed.CustomName {
		t.Fatalf("unexpected renamed device: %+v", renamed)
	}

	pairRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/pairing-code", f.token, map[string]bool{"rotate": true})
	if pairRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/auth/pairing-code got %d: %s", pairRec.Code, pairRec.Body.String())
	}
	var paired restapi.PairingCodeResponse
	if err := json.NewDecoder(pairRec.Body).Decode(&paired); err != nil {
		t.Fatal(err)
	}
	if paired.Code == "" || paired.PairUri == "" || paired.ServerUrl == "" {
		t.Fatalf("incomplete pairing code response: %+v", paired)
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
	var ticket restapi.RecoveryTicket
	if err := json.NewDecoder(okRec.Body).Decode(&ticket); err != nil {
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
	req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/auth/signin", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:43210"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Client-Platform", "web")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/auth/signin got %d: %s", rec.Code, rec.Body.String())
	}
	var tokens restapi.TokenPair
	if err := json.NewDecoder(rec.Body).Decode(&tokens); err != nil {
		t.Fatal(err)
	}

	listRec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/devices?filter=web", tokens.AccessToken, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/devices?filter=web got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed restapi.DeviceList
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	var foundCurrent bool
	for _, dev := range listed.Devices {
		if dev.Current && dev.Kind == restapi.DeviceKindWeb {
			foundCurrent = true
			break
		}
	}
	if !foundCurrent {
		t.Fatalf("expected current session to be classified as web device, got %+v", listed.Devices)
	}
}
