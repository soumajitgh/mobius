package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"go.uber.org/zap"
)

func TestSQLiteRestartPreservesIdentity(t *testing.T) {
	dataDir, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{SandboxLimits: sandbox.DefaultLimits(), Host: "127.0.0.1", Port: freeTestPort(t),
		DataDir: dataDir, Secret: make([]byte, 32), EventRetention: 256}
	keys, err := llm.LoadEnvironmentKeys(func(name string) (string, bool) {
		if name == "MOBIUS_SERVER_OPENAI_API_KEY" {
			return "test-provider-key", true
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg.LLMEnvironment = keys
	// A fine-grained token is refused before any request, so this needs no network.
	cfg.GitEnvironment = gitprovider.EnvironmentTokens{gitprovider.GitHub: "github_pat_demo1234567890"}
	client := &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	base := "http://" + cfg.Address()
	const credentials = `{"email":"admin@example.org","password":"test-only password"}`
	const bootstrap = `{"name":"Ada Lovelace","email":"admin@example.org","password":"test-only password","password_confirmation":"test-only password"}`
	var original identityhttp.Account
	var originalTokens identityhttp.TokenPair
	t.Run("onboard", func(t *testing.T) {
		startTestServer(t, client, cfg)
		requestTestJSON(t, client, base, "POST", "/api/v1/auth/setup", bootstrap, "", 201, &original)
		requestTestJSON(t, client, base, "POST", "/api/v1/auth/login", credentials, "", 200, &originalTokens)
		requestTestJSON(t, client, base, "GET", "/api/v1/account", "", originalTokens.AccessToken, 200, &original)
		if original.Name != "Ada Lovelace" {
			t.Fatalf("unexpected onboarded name: %q", original.Name)
		}
		var connections providerhttp.ProviderConnectionList
		requestTestJSON(t, client, base, "GET", "/api/v1/providers/connections", "", originalTokens.AccessToken, 200, &connections)
		items := connections.Connections
		if len(items) != 2 || items[0].ProviderID != "github" || items[0].Status != "invalid" || !items[0].Managed ||
			items[1].ID != "env-openai" || !items[1].Managed {
			t.Fatalf("expected managed GitHub and OpenAI connections, got %+v", items)
		}

	})
	t.Run("restart", func(t *testing.T) {
		startTestServer(t, client, cfg)
		requestTestJSON(t, client, base, "POST", "/api/v1/auth/setup", bootstrap, "", 409, nil)
		var rotated identityhttp.TokenPair
		requestTestJSON(t, client, base, "POST", "/api/v1/auth/refresh", `{"refresh_token":"`+originalTokens.RefreshToken+`"}`, "", 200, &rotated)
		var current identityhttp.Account
		requestTestJSON(t, client, base, "GET", "/api/v1/account", "", rotated.AccessToken, 200, &current)
		if current.Id != original.Id || current.Role != original.Role || current.Role != "admin" {
			t.Fatalf("unexpected account on restart: %+v", current)
		}
		var fresh identityhttp.TokenPair
		requestTestJSON(t, client, base, "POST", "/api/v1/auth/login", credentials, "", 200, &fresh)
		requestTestJSON(t, client, base, "GET", "/api/v1/account", "", fresh.AccessToken, 200, &current)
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
	var owner, status, reason string
	var managed bool
	if err := db.Pool.QueryRowContext(t.Context(), "SELECT owner_id, managed, status, status_reason FROM git_connections WHERE provider='github'").Scan(&owner, &managed, &status, &reason); err != nil {
		t.Fatalf("onboarding did not sync the environment Git token: %v", err)
	}
	if owner != original.Id.String() || !managed || status != "invalid" || reason != "token_type" {
		t.Fatalf("environment Git token = %s %v %s %s", owner, managed, status, reason)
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
	cfg := config.Config{SandboxLimits: sandbox.DefaultLimits(), DataDir: dataDir, Host: "127.0.0.1", Secret: make([]byte, 32)}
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
		+ (SELECT count(*) FROM goose_db_version WHERE version_id = 20261216000001)`).Scan(&committed)
	if err != nil || committed != 0 {
		t.Fatalf("failed baseline left schema or version records: %d, %v", committed, err)
	}
}

func TestDevelopmentRootUserSyncedOnStartup(t *testing.T) {
	client := &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)

	t.Run("syncs root user across startups in development", func(t *testing.T) {
		dataDir, err := config.NewDataDir(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var initialTokens identityhttp.TokenPair
		t.Run("initial boot creates root admin", func(t *testing.T) {
			cfg := config.Config{SandboxLimits: sandbox.DefaultLimits(),
				Host:           "127.0.0.1",
				Port:           freeTestPort(t),
				DataDir:        dataDir,
				Secret:         make([]byte, 32),
				EventRetention: 256,
				Production:     false,
				DevRootUser:    &config.DevRootUser{Email: "root@example.org", Password: "first-dev-password"},
			}
			base := startTestServer(t, client, cfg)
			var status struct {
				Initialized bool `json:"initialized"`
			}
			requestTestJSON(t, client, base, "GET", "/api/v1/auth/setup", "", "", 200, &status)
			if !status.Initialized {
				t.Fatal("expected initialized=true")
			}
			requestTestJSON(t, client, base, "POST", "/api/v1/auth/login", `{"email":"root@example.org","password":"first-dev-password"}`, "", 200, &initialTokens)
			var account identityhttp.Account
			requestTestJSON(t, client, base, "GET", "/api/v1/account", "", initialTokens.AccessToken, 200, &account)
			if string(account.Email) != "root@example.org" || account.Role != "admin" || account.Name != "Administrator" {
				t.Fatalf("unexpected bootstrapped account: %+v", account)
			}
		})

		t.Run("restart with same credentials preserves session", func(t *testing.T) {
			cfg := config.Config{SandboxLimits: sandbox.DefaultLimits(),
				Host:           "127.0.0.1",
				Port:           freeTestPort(t),
				DataDir:        dataDir,
				Secret:         make([]byte, 32),
				EventRetention: 256,
				Production:     false,
				DevRootUser:    &config.DevRootUser{Email: "root@example.org", Password: "first-dev-password"},
			}
			base := startTestServer(t, client, cfg)
			requestTestJSON(t, client, base, "POST", "/api/v1/auth/refresh", `{"refresh_token":"`+initialTokens.RefreshToken+`"}`, "", 200, &initialTokens)
		})

		t.Run("restart with updated password rotates credentials and revokes sessions", func(t *testing.T) {
			cfg := config.Config{SandboxLimits: sandbox.DefaultLimits(),
				Host:           "127.0.0.1",
				Port:           freeTestPort(t),
				DataDir:        dataDir,
				Secret:         make([]byte, 32),
				EventRetention: 256,
				Production:     false,
				DevRootUser:    &config.DevRootUser{Email: "root@example.org", Password: "second-dev-password"},
			}
			base := startTestServer(t, client, cfg)
			requestTestJSON(t, client, base, "POST", "/api/v1/auth/refresh", `{"refresh_token":"`+initialTokens.RefreshToken+`"}`, "", 401, nil)
			requestTestJSON(t, client, base, "POST", "/api/v1/auth/login", `{"email":"root@example.org","password":"first-dev-password"}`, "", 401, nil)
			requestTestJSON(t, client, base, "POST", "/api/v1/auth/login", `{"email":"root@example.org","password":"second-dev-password"}`, "", 200, nil)
		})

		t.Run("restart with new email renames the sole account", func(t *testing.T) {
			cfg := config.Config{SandboxLimits: sandbox.DefaultLimits(),
				Host:           "127.0.0.1",
				Port:           freeTestPort(t),
				DataDir:        dataDir,
				Secret:         make([]byte, 32),
				EventRetention: 256,
				Production:     false,
				DevRootUser:    &config.DevRootUser{Email: "other@example.org", Password: "different password"},
			}
			base := startTestServer(t, client, cfg)
			requestTestJSON(t, client, base, "POST", "/api/v1/auth/login", `{"email":"other@example.org","password":"different password"}`, "", 200, nil)
			requestTestJSON(t, client, base, "POST", "/api/v1/auth/login", `{"email":"root@example.org","password":"second-dev-password"}`, "", 401, nil)
		})
	})

	t.Run("ignored in production", func(t *testing.T) {
		dataDir, err := config.NewDataDir(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cfg := config.Config{SandboxLimits: sandbox.DefaultLimits(),
			Host:           "127.0.0.1",
			Port:           freeTestPort(t),
			DataDir:        dataDir,
			Secret:         make([]byte, 32),
			EventRetention: 256,
			Production:     true,
			Proxy:          netip.MustParsePrefix("127.0.0.1/32"),
			DevRootUser:    &config.DevRootUser{Email: "root@example.org", Password: "test-only password"},
		}
		base := startTestServer(t, client, cfg)
		var status struct {
			Initialized bool `json:"initialized"`
		}
		requestTestJSON(t, client, base, "GET", "/api/v1/auth/setup", "", "", 200, &status, "https")
		if status.Initialized {
			t.Fatal("expected initialized=false in production")
		}
	})
}

func TestStartupHookFailurePreventsListener(t *testing.T) {
	dataDir, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hookErr := errors.New("boom")
	cfg := config.Config{SandboxLimits: sandbox.DefaultLimits(),
		Host:           "127.0.0.1",
		Port:           freeTestPort(t),
		DataDir:        dataDir,
		Secret:         make([]byte, 32),
		EventRetention: 256,
	}
	err = Run(t.Context(), cfg, zap.NewNop().Sugar(), func(context.Context) error {
		return hookErr
	})
	if !errors.Is(err, hookErr) {
		t.Fatalf("Run() error = %v, want %v", err, hookErr)
	}
}

func freeTestPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func startTestServer(t *testing.T, client *http.Client, cfg config.Config) string {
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
	base := "http://" + cfg.Address()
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
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/readyz", nil)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Production {
				req.Header.Set("X-Forwarded-Proto", "https")
			}
			response, err := client.Do(req)
			if err == nil {
				response.Body.Close()
				if response.StatusCode == http.StatusOK {
					return base
				}
			}
		}
	}
}

func requestTestJSON(t *testing.T, client *http.Client, base, method, route, body, token string, status int, out any, forwardedProto ...string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, base+route, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if len(forwardedProto) > 0 && forwardedProto[0] != "" {
		req.Header.Set("X-Forwarded-Proto", forwardedProto[0])
	}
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
		if err := json.NewDecoder(response.Body).Decode(&httpkit.Envelope[any]{Data: out}); err != nil {
			t.Fatal(err)
		}
	}
}
