package runner

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckHealth(t *testing.T) {
	t.Run("runner API", func(t *testing.T) {
		server := httptest.NewServer(handler())
		defer server.Close()

		if err := CheckHealth(t.Context(), server.URL); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("unexpected response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"status":"starting"}`))
		}))
		defer server.Close()

		if err := CheckHealth(t.Context(), server.URL); err == nil {
			t.Fatal("CheckHealth accepted a runner that is still starting")
		}
	})

	t.Run("redirect", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.Handle("/redirected/", http.StripPrefix("/redirected", handler()))
		mux.HandleFunc(healthPath, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/redirected"+healthPath, http.StatusTemporaryRedirect)
		})
		server := httptest.NewServer(mux)
		defer server.Close()

		if err := CheckHealth(t.Context(), server.URL); err == nil {
			t.Fatal("CheckHealth accepted a redirect")
		}
	})
}

func TestHealthMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, healthPath, nil)
	response := httptest.NewRecorder()

	handler().ServeHTTP(response, req)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST %s returned %d, want %d", healthPath, response.Code, http.StatusMethodNotAllowed)
	}
}
