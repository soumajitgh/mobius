package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequiredSecret(t *testing.T) {
	for _, raw := range []string{"", "broken", base64.StdEncoding.EncodeToString(make([]byte, 31))} {
		_, e := Load(func(k string) (string, bool) {
			if k == "MOBIUS_SERVER_SECRET_TOKEN" {
				return raw, true
			}
			return "", false
		})
		if e == nil {
			t.Fatal("accepted missing or invalid secret")
		}
	}
}

func TestLoadDataDir(t *testing.T) {
	lookup := func(values map[string]string) func(string) (string, bool) {
		return func(key string) (string, bool) { value, ok := values[key]; return value, ok }
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	checkLayout := func(values map[string]string, root string) {
		t.Helper()
		layout, err := LoadDataDir(lookup(values))
		if err != nil {
			t.Fatal(err)
		}
		if got, want := layout.DatabasePath(), filepath.Join(root, "db", "mobius.db"); got != want {
			t.Errorf("database path = %q, want %q", got, want)
		}
		if got, want := layout.LLMStorePath(), filepath.Join(root, "credentials", "providers.json"); got != want {
			t.Errorf("LLM store path = %q, want %q", got, want)
		}
		if got, want := layout.ProjectsPath(), filepath.Join(root, "projects"); got != want {
			t.Errorf("projects path = %q, want %q", got, want)
		}
	}
	checkLayout(nil, filepath.Join(home, ".mobius"))
	root := filepath.Join(t.TempDir(), ".mobius")
	checkLayout(map[string]string{"MOBIUS_SERVER_DATA_DIR": root}, root)
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("loading configuration should leave the data directory absent, got %v", err)
	}
	for _, path := range []string{"", "relative", "~/.mobius"} {
		if _, err := LoadDataDir(lookup(map[string]string{"MOBIUS_SERVER_DATA_DIR": path})); err == nil {
			t.Errorf("accepted data directory %q", path)
		}
	}
}

func TestLoadDevRootUser(t *testing.T) {
	secret := base64.StdEncoding.EncodeToString(make([]byte, 32))
	dataDir := filepath.Join(t.TempDir(), ".mobius")
	load := func(overrides map[string]string) (Config, error) {
		values := map[string]string{
			"MOBIUS_SERVER_SECRET_TOKEN": secret,
			"MOBIUS_SERVER_DATA_DIR":     dataDir,
		}
		for k, v := range overrides {
			values[k] = v
		}
		return Load(func(key string) (string, bool) {
			value, ok := values[key]
			return value, ok
		})
	}

	cfg, err := load(map[string]string{"MOBIUS_SERVER_APP_ENV": "development"})
	if err != nil {
		t.Fatalf("development without dev root user: %v", err)
	}
	if cfg.DevRootUser != nil {
		t.Fatalf("expected nil DevRootUser when unset, got %+v", cfg.DevRootUser)
	}

	cfg, err = load(map[string]string{
		"MOBIUS_SERVER_APP_ENV":           "development",
		"MOBIUS_SERVER_DEV_ROOT_EMAIL":    "  ",
		"MOBIUS_SERVER_DEV_ROOT_PASSWORD": "",
	})
	if err != nil {
		t.Fatalf("development with empty dev root user: %v", err)
	}
	if cfg.DevRootUser != nil {
		t.Fatalf("expected nil DevRootUser when empty, got %+v", cfg.DevRootUser)
	}

	cfg, err = load(map[string]string{
		"MOBIUS_SERVER_APP_ENV":           "development",
		"MOBIUS_SERVER_DEV_ROOT_EMAIL":    "  Admin@Example.org ",
		"MOBIUS_SERVER_DEV_ROOT_PASSWORD": "test-only password",
	})
	if err != nil {
		t.Fatalf("development with valid dev root user: %v", err)
	}
	if cfg.DevRootUser == nil || cfg.DevRootUser.Email != "admin@example.org" || cfg.DevRootUser.Password != "test-only password" {
		t.Fatalf("unexpected DevRootUser: %+v", cfg.DevRootUser)
	}

	for _, invalid := range []map[string]string{
		{"MOBIUS_SERVER_APP_ENV": "development", "MOBIUS_SERVER_DEV_ROOT_EMAIL": "admin@example.org"},
		{"MOBIUS_SERVER_APP_ENV": "development", "MOBIUS_SERVER_DEV_ROOT_PASSWORD": "test-only password"},
		{"MOBIUS_SERVER_APP_ENV": "development", "MOBIUS_SERVER_DEV_ROOT_EMAIL": "not-an-email", "MOBIUS_SERVER_DEV_ROOT_PASSWORD": "test-only password"},
		{"MOBIUS_SERVER_APP_ENV": "development", "MOBIUS_SERVER_DEV_ROOT_EMAIL": "admin@example.org", "MOBIUS_SERVER_DEV_ROOT_PASSWORD": "short"},
		{"MOBIUS_SERVER_APP_ENV": "development", "MOBIUS_SERVER_DEV_ROOT_EMAIL": "admin@example.org", "MOBIUS_SERVER_DEV_ROOT_PASSWORD": strings.Repeat("a", 129)},
	} {
		if _, err := load(invalid); err == nil {
			t.Errorf("expected error for invalid dev root config %+v", invalid)
		}
	}

	for _, env := range []string{"", "production"} {
		overrides := map[string]string{
			"MOBIUS_SERVER_DEV_ROOT_EMAIL":    "not-an-email",
			"MOBIUS_SERVER_DEV_ROOT_PASSWORD": "short",
		}
		if env != "" {
			overrides["MOBIUS_SERVER_APP_ENV"] = env
		}
		cfg, err := load(overrides)
		if err != nil {
			t.Fatalf("production (%q) should ignore dev root user, got %v", env, err)
		}
		if cfg.DevRootUser != nil {
			t.Fatalf("production (%q) expected nil DevRootUser, got %+v", env, cfg.DevRootUser)
		}
	}
}

func TestLoadPush(t *testing.T) {
	load := func(push string) (Config, error) {
		values := map[string]string{
			"MOBIUS_SERVER_SECRET_TOKEN": base64.StdEncoding.EncodeToString(make([]byte, 32)),
			"MOBIUS_SERVER_DATA_DIR":     t.TempDir(),
			"MOBIUS_SERVER_PUSH":         push,
		}
		return Load(func(k string) (string, bool) { v, ok := values[k]; return v, ok })
	}
	if cfg, err := load(""); err != nil || cfg.ExpoPush {
		t.Fatalf("default = %v, %v", cfg.ExpoPush, err)
	}
	if cfg, err := load("expo"); err != nil || !cfg.ExpoPush {
		t.Fatalf("expo = %v, %v", cfg.ExpoPush, err)
	}
	if _, err := load("fcm"); err == nil || !strings.Contains(err.Error(), "MOBIUS_SERVER_PUSH") {
		t.Fatalf("unknown provider = %v", err)
	}
}

func TestLoadDevAutolink(t *testing.T) {
	load := func(env, autolink string) (Config, error) {
		values := map[string]string{
			"MOBIUS_SERVER_SECRET_TOKEN": base64.StdEncoding.EncodeToString(make([]byte, 32)),
			"MOBIUS_SERVER_DATA_DIR":     t.TempDir(),
		}
		if env != "" {
			values["MOBIUS_SERVER_APP_ENV"] = env
		}
		if autolink != "" {
			values["MOBIUS_SERVER_DEV_AUTOLINK"] = autolink
		}
		return Load(func(k string) (string, bool) { v, ok := values[k]; return v, ok })
	}

	if cfg, err := load("development", ""); err != nil || cfg.DevAutolink {
		t.Fatalf("development default = %v, %v", cfg.DevAutolink, err)
	}
	if cfg, err := load("development", "true"); err != nil || !cfg.DevAutolink {
		t.Fatalf("development true = %v, %v", cfg.DevAutolink, err)
	}
	if cfg, err := load("development", "1"); err != nil || !cfg.DevAutolink {
		t.Fatalf("development 1 = %v, %v", cfg.DevAutolink, err)
	}
	if cfg, err := load("development", "false"); err != nil || cfg.DevAutolink {
		t.Fatalf("development false = %v, %v", cfg.DevAutolink, err)
	}
	if _, err := load("development", "yes"); err == nil || !strings.Contains(err.Error(), "MOBIUS_SERVER_DEV_AUTOLINK") {
		t.Fatalf("development invalid = %v", err)
	}
	// Production always ignores MOBIUS_SERVER_DEV_AUTOLINK.
	if cfg, err := load("production", "true"); err != nil || cfg.DevAutolink {
		t.Fatalf("production true = %v, %v", cfg.DevAutolink, err)
	}
}

func TestLoadDevWebURL(t *testing.T) {
	load := func(env, raw string) (Config, error) {
		values := map[string]string{
			"MOBIUS_SERVER_SECRET_TOKEN": base64.StdEncoding.EncodeToString(make([]byte, 32)),
			"MOBIUS_SERVER_DATA_DIR":     t.TempDir(),
		}
		if env != "" {
			values["MOBIUS_SERVER_APP_ENV"] = env
		}
		if raw != "" {
			values["MOBIUS_SERVER_DEV_WEB_URL"] = raw
		}
		return Load(func(k string) (string, bool) { v, ok := values[k]; return v, ok })
	}

	if cfg, err := load("development", ""); err != nil || cfg.DevWebURL != "" {
		t.Fatalf("development default = %q, %v", cfg.DevWebURL, err)
	}
	if cfg, err := load("development", "  HTTP://Localhost:5173/ "); err != nil || cfg.DevWebURL != "http://localhost:5173" {
		t.Fatalf("development normalized = %q, %v", cfg.DevWebURL, err)
	}
	if cfg, err := load("development", "http://127.0.0.1:5173"); err != nil || cfg.DevWebURL != "http://127.0.0.1:5173" {
		t.Fatalf("development ipv4 = %q, %v", cfg.DevWebURL, err)
	}
	for _, bad := range []string{
		"ftp://localhost:5173",
		"http://localhost:5173/web",
		"http://localhost:5173?foo=bar",
		"http://user:pass@localhost:5173",
		"not-a-url",
	} {
		if _, err := load("development", bad); err == nil || !strings.Contains(err.Error(), "MOBIUS_SERVER_DEV_WEB_URL") {
			t.Errorf("load(development, %q) = %v, want MOBIUS_SERVER_DEV_WEB_URL error", bad, err)
		}
	}
	// Production always ignores MOBIUS_SERVER_DEV_WEB_URL.
	if cfg, err := load("production", "not-a-url"); err != nil || cfg.DevWebURL != "" {
		t.Fatalf("production invalid = %q, %v", cfg.DevWebURL, err)
	}
	if cfg, err := load("", "http://localhost:5173"); err != nil || cfg.DevWebURL != "" {
		t.Fatalf("default production valid = %q, %v", cfg.DevWebURL, err)
	}
}

func TestLoadSandboxImages(t *testing.T) {
	load := func(images string) (Config, error) {
		values := map[string]string{
			"MOBIUS_SERVER_SECRET_TOKEN":   base64.StdEncoding.EncodeToString(make([]byte, 32)),
			"MOBIUS_SERVER_DATA_DIR":       t.TempDir(),
			"MOBIUS_SERVER_SANDBOX_IMAGES": images,
		}
		return Load(func(k string) (string, bool) { v, ok := values[k]; return v, ok })
	}
	if cfg, err := load(""); err != nil || len(cfg.SandboxImages) != 0 {
		t.Fatalf("default = %v, %v", cfg.SandboxImages, err)
	}
	cfg, err := load(`{"ruby":"registry.example.com/team/mobius-ruby:3.3","jdk-21":"mobius-jdk"}`)
	if err != nil || len(cfg.SandboxImages) != 2 || cfg.SandboxImages["ruby"] != "registry.example.com/team/mobius-ruby:3.3" {
		t.Fatalf("images = %v, %v", cfg.SandboxImages, err)
	}
	for _, bad := range []string{
		`["ruby"]`, `{"ruby":1}`, `{"ruby":"a"} {}`, `{"Ruby":"mobius-ruby"}`, `{"-ruby":"mobius-ruby"}`,
		`{"ruby":""}`, `{"ruby":" mobius-ruby"}`, `{"ruby":"Not A Reference"}`,
		`{"` + strings.Repeat("a", 64) + `":"mobius-ruby"}`,
	} {
		if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "MOBIUS_SERVER_SANDBOX_IMAGES") {
			t.Errorf("load(%s) = %v", bad, err)
		}
	}
}

func TestLoadCORSOrigins(t *testing.T) {
	load := func(origins string) (Config, error) {
		values := map[string]string{
			"MOBIUS_SERVER_SECRET_TOKEN": base64.StdEncoding.EncodeToString(make([]byte, 32)),
			"MOBIUS_SERVER_DATA_DIR":     t.TempDir(),
			"MOBIUS_SERVER_CORS_ORIGINS": origins,
		}
		return Load(func(k string) (string, bool) { v, ok := values[k]; return v, ok })
	}

	if cfg, err := load(""); err != nil || len(cfg.CORSOrigins) != 0 {
		t.Fatalf("default = %v, %v", cfg.CORSOrigins, err)
	}
	cfg, err := load(" https://App.Example.com/ , http://localhost:5173, https://app.example.com ")
	if err != nil {
		t.Fatalf("valid origins failed: %v", err)
	}
	if len(cfg.CORSOrigins) != 2 || cfg.CORSOrigins[0] != "https://app.example.com" || cfg.CORSOrigins[1] != "http://localhost:5173" {
		t.Fatalf("unexpected normalized origins: %+v", cfg.CORSOrigins)
	}
	for _, bad := range []string{
		"*",
		"https://*.example.com",
		"ftp://example.com",
		"https://example.com/app",
		"https://example.com?a=1",
		"https://user:pass@example.com",
		"not-a-url",
	} {
		if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "MOBIUS_SERVER_CORS_ORIGINS") {
			t.Errorf("load(%q) = %v, want MOBIUS_SERVER_CORS_ORIGINS error", bad, err)
		}
	}
}
