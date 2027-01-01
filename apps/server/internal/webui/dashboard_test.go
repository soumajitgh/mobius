package webui_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/soumajitgh/mobius/apps/server/internal/webui"
)

func TestDashboard(t *testing.T) {
	const index = "<!doctype html><div id='root'></div>"
	handler := webui.NewDashboard(fstest.MapFS{
		"index.html":          {Data: []byte(index)},
		"favicon.svg":         {Data: []byte("<svg></svg>")},
		"assets/main-1234.js": {Data: []byte("console.log('ok')")},
	})

	for _, tc := range []struct {
		path        string
		status      int
		body        string
		contentType string
		cache       string
	}{
		{"/web", 200, index, "text/html", "no-cache"},
		{"/web/", 200, index, "text/html", "no-cache"},
		{"/web/sessions/abc", 200, index, "text/html", "no-cache"},
		{"/web/projects/v1.2", 200, index, "text/html", "no-cache"},
		{"/web/../../etc/passwd", 200, index, "text/html", "no-cache"},
		{"/web/favicon.svg", 200, "<svg></svg>", "image/svg+xml", "no-cache"},
		{"/web/assets/main-1234.js", 200, "console.log('ok')", "text/javascript", "public, max-age=31536000, immutable"},
		{"/web/assets/gone.js", 404, "404 page not found\n", "text/plain", ""},
	} {
		req := httptest.NewRequest(http.MethodGet, "/web", nil)
		req.URL.Path = tc.path
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status || rec.Body.String() != tc.body {
			t.Errorf("GET %s = %d %q, want %d %q", tc.path, rec.Code, rec.Body, tc.status, tc.body)
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, tc.contentType) {
			t.Errorf("GET %s Content-Type = %q, want %q", tc.path, got, tc.contentType)
		}
		if got := rec.Header().Get("Cache-Control"); got != tc.cache {
			t.Errorf("GET %s Cache-Control = %q, want %q", tc.path, got, tc.cache)
		}
		if tc.status == http.StatusOK && !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self';") {
			t.Errorf("GET %s has no script policy", tc.path)
		}
	}
}
