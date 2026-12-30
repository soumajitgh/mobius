package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
)

func TestAccountReportsDeviceModel(t *testing.T) {
	f := newProjectFixture(t)
	for _, model := range []string{"Pixel%209%20Pro", "", "bad%zz", "bad%00model", strings.Repeat("a", 81)} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/account", nil)
		req.Header.Set("Authorization", "Bearer "+f.token)
		if model != "" {
			req.Header.Set("X-Mobius-Device-Model", model)
		}
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("account status %d", rec.Code)
		}
		devices, err := f.users.ListDevices(t.Context(), f.owner)
		if err != nil || len(devices) != 1 || devices[0].Model != "Pixel 9 Pro" || devices[0].Kind != identity.DeviceKindMobile {
			t.Fatalf("device after %q = %+v, %v", model, devices, err)
		}
	}
}
