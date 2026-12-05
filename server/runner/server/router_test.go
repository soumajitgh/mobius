package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/soumajitgh/mobius/server/runner/protocol"
	"github.com/stretchr/testify/require"
)

func TestPrivateAPI(t *testing.T) {
	const token = "runner_test_token"
	info := protocol.Info{SandboxID: "sandbox-1", Generation: 3, RunnerVersion: "0.1.0", APIVersion: "v1"}
	var ready atomic.Bool
	var logs bytes.Buffer
	r := New(info, token, ready.Load, slog.New(slog.NewJSONHandler(&logs, nil)))
	for _, tc := range []struct {
		method, path, auth, want string
		ready                    bool
		status                   int
	}{
		{http.MethodGet, protocol.HealthPath, "", `{"error":{"code":"UNAUTHORIZED","message":"Invalid authentication token"}}`, false, 401},
		{http.MethodGet, protocol.ReadyPath, "Bearer wrong_token", `{"error":{"code":"UNAUTHORIZED","message":"Invalid authentication token"}}`, false, 401},
		{http.MethodGet, protocol.InfoPath, "Bearer " + token + " extra", `{"error":{"code":"UNAUTHORIZED","message":"Invalid authentication token"}}`, false, 401},
		{http.MethodGet, protocol.HealthPath, "Bearer " + token, `{"status":"healthy"}`, false, 200},
		{http.MethodGet, protocol.ReadyPath, "Bearer " + token, `{"status":"not_ready"}`, false, 503},
		{http.MethodGet, protocol.ReadyPath, "Bearer " + token, `{"status":"ready"}`, true, 200},
		{http.MethodGet, protocol.InfoPath, "Bearer " + token, `{"sandbox_id":"sandbox-1","generation":3,"runner_version":"0.1.0","api_version":"v1"}`, true, 200},
		{http.MethodGet, protocol.BasePath + "/" + token, "Bearer " + token, `{"error":{"code":"NOT_FOUND","message":"Unknown Runner endpoint"}}`, true, 404},
		{http.MethodPost, protocol.InfoPath, "Bearer " + token, `{"error":{"code":"METHOD_NOT_ALLOWED","message":"Method not allowed"}}`, true, 405},
	} {
		ready.Store(tc.ready)
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", tc.auth)
		req.Header.Set("X-Request-Id", token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		require.Equal(t, tc.status, rec.Code, "%s %s", tc.method, tc.path)
		require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		require.NotEmpty(t, rec.Header().Get("X-Request-Id"))
		require.NotEqual(t, token, rec.Header().Get("X-Request-Id"))
		require.JSONEq(t, tc.want, rec.Body.String())
		if tc.status == 405 {
			require.Equal(t, http.MethodGet, rec.Header().Get("Allow"))
		}
	}
	require.NotContains(t, logs.String(), token)
	require.NotContains(t, logs.String(), "wrong_token")
}

func TestPrivateAPIRecoversWithoutLoggingPanicValue(t *testing.T) {
	var logs bytes.Buffer
	r := New(protocol.Info{}, "valid", func() bool { panic("secret panic") }, slog.New(slog.NewJSONHandler(&logs, nil)))
	req := httptest.NewRequest(http.MethodGet, protocol.ReadyPath, nil)
	req.Header.Set("Authorization", "Bearer valid")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.JSONEq(t, `{"error":{"code":"INTERNAL_ERROR","message":"Internal Runner error"}}`, rec.Body.String())
	require.Contains(t, logs.String(), `"status":500`)
	require.NotContains(t, logs.String(), "secret panic")
}
