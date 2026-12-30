package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestMain points the Docker client at a minimal fake Engine, because the
// server requires Docker at startup. It answers the version ping and reports
// no containers, which is all startup recovery needs for fresh data.
func TestMain(m *testing.M) {
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.47")
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = w.Write([]byte("OK"))
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]"))
		default:
			http.NotFound(w, r)
		}
	}))
	os.Setenv("DOCKER_HOST", "tcp://"+engine.Listener.Addr().String())
	code := m.Run()
	engine.Close()
	os.Exit(code)
}
