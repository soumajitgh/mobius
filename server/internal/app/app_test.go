package app

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

func TestSQLiteRestartPreservesIdentity(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dataDir, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		DataDir: dataDir, Secret: make([]byte, 32), EventRetention: 256}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: time.Second}
	t.Cleanup(client.CloseIdleConnections)
	base := "http://" + cfg.Address()
	start := func(t *testing.T) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		var runErr error
		go func() {
			runErr = Run(ctx, cfg, zap.NewNop().Sugar())
			close(done)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
			if runErr != nil {
				t.Error(runErr)
			}
		})
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		probe := time.NewTicker(20 * time.Millisecond)
		defer probe.Stop()
		for {
			select {
			case <-done:
				t.Fatalf("server stopped before readiness: %v", runErr)
			case <-deadline.C:
				t.Fatal("server did not become ready")
			case <-probe.C:
				response, err := client.Get(base + "/readyz")
				if err == nil {
					response.Body.Close()
					if response.StatusCode == http.StatusOK {
						return
					}
				}
			}
		}
	}
	request := func(t *testing.T, method, route, body, token string, status int, out any) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, base+route, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != status {
			t.Fatalf("%s %s returned %d, want %d", method, route, response.StatusCode, status)
		}
		if out != nil {
			if err := json.NewDecoder(response.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	const credentials = `{"email":"admin@example.org","password":"test-only password"}`
	const bootstrap = `{"email":"admin@example.org","password":"test-only password","password_confirmation":"test-only password"}`
	var original api.Account
	var originalTokens api.TokenPair
	t.Run("onboard", func(t *testing.T) {
		start(t)
		request(t, "POST", "/api/v1/onboarding", bootstrap, "", 201, nil)
		request(t, "POST", "/api/v1/auth/signin", credentials, "", 200, &originalTokens)
		request(t, "GET", "/api/v1/auth/me", "", originalTokens.AccessToken, 200, &original)
	})
	t.Run("restart", func(t *testing.T) {
		start(t)
		request(t, "POST", "/api/v1/onboarding", bootstrap, "", 409, nil)
		var rotated api.TokenPair
		request(t, "POST", "/api/v1/auth/refresh", `{"refresh_token":"`+originalTokens.RefreshToken+`"}`, "", 200, &rotated)
		var current api.Account
		request(t, "GET", "/api/v1/auth/me", "", rotated.AccessToken, 200, &current)
		if current.Id != original.Id || current.Role != original.Role || current.Role != "admin" {
			t.Fatalf("unexpected account on restart: %+v", current)
		}
		var fresh api.TokenPair
		request(t, "POST", "/api/v1/auth/signin", credentials, "", 200, &fresh)
		request(t, "GET", "/api/v1/auth/me", "", fresh.AccessToken, 200, &current)
		if current.Id != original.Id || current.Role != original.Role {
			t.Fatalf("unexpected account on sign-in: %+v", current)
		}
	})
	db, err := database.OpenSQLite(t.Context(), cfg.DataDir.DatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pending, err := provider.HasPending(t.Context()); err != nil || pending {
		t.Fatalf("pending migrations after restart: %v, %v", pending, err)
	}
}

func TestFailedSQLiteMigrationPreventsStartup(t *testing.T) {
	dataDir, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := dataDir.DatabasePath()
	if err := database.PrepareSQLite(path); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Pool.ExecContext(t.Context(), "CREATE TABLE users (id TEXT)")
	closeErr := db.Pool.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("prepare failing database: %v, %v", err, closeErr)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cfg := config.Config{DataDir: dataDir, Host: "127.0.0.1", Secret: make([]byte, 32)}
	err = Run(ctx, cfg, zap.NewNop().Sugar())
	if err == nil || !strings.Contains(err.Error(), "apply SQLite migrations") || !strings.Contains(err.Error(), path) {
		t.Fatalf("startup migration error: %v", err)
	}
	db, err = database.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	var committed int
	err = db.Pool.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM sqlite_schema WHERE name = 'instance_state')
		+ (SELECT count(*) FROM goose_db_version WHERE version_id = 20261205000000)`).Scan(&committed)
	if err != nil || committed != 0 {
		t.Fatalf("failed baseline left schema or version records: %d, %v", committed, err)
	}
}
