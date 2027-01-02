package restapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
)

func TestCurrentAuthSessionModel(t *testing.T) {
	f := newProjectFixture(t)
	path := "/api/v1/auth/sessions/current"
	for _, model := range []string{"", "  ", "bad\x00model", strings.Repeat("a", 81)} {
		rec := doAuthedJSON(t, f.router, http.MethodPatch, path, f.token, map[string]string{"model": model})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("model %q got %d", model, rec.Code)
		}
	}
	rec := doAuthedJSON(t, f.router, http.MethodPatch, path, f.token, map[string]string{"model": "Pixel 9 Pro"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("patch got %d: %s", rec.Code, rec.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/account", nil)
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("X-Mobius-Device-Model", "Other")
	rec = httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get account got %d", rec.Code)
	}
	devices, err := f.users.ListDevices(t.Context(), f.owner)
	if err != nil || len(devices) != 1 || devices[0].Model != "Pixel 9 Pro" || devices[0].Kind != identity.DeviceKindMobile {
		t.Fatalf("devices = %+v, %v", devices, err)
	}
}
