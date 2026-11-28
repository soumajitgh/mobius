package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealth(t *testing.T) {
	for name, handler := range map[string]http.Handler{
		"handler": http.HandlerFunc(healthHandler{}.GetHealth),
		"router":  NewRouter(slog.New(slog.NewTextHandler(io.Discard, nil))),
	} {
		t.Run(name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
			if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/json" ||
				response.Body.String() != "{\"status\":\"ok\"}\n" {
				t.Fatalf("unexpected response: %d %v %q", response.Code, response.Header(), response.Body)
			}
		})
	}
}

func TestRoutes(t *testing.T) {
	router := NewRouter(slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, method := range []string{http.MethodPost, http.MethodHead, http.MethodOptions} {
		t.Run(method, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(method, "/healthz", nil))
			if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet {
				t.Fatalf("unexpected response: %d %v", response.Code, response.Header())
			}
		})
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/healthz", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("unexpected response: %d", response.Code)
	}
}
