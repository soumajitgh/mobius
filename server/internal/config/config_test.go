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
			if k == "MOBIUS_SECRET_TOKEN" {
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
	if path, err := LoadDataDir(lookup(nil)); err != nil || path != filepath.Join(home, ".mobius") {
		t.Fatalf("default data directory = %q, %v", path, err)
	}
	root := t.TempDir()
	if path, err := LoadDataDir(lookup(map[string]string{"MOBIUS_DATA_DIR": root})); err != nil || path != root {
		t.Fatalf("explicit data directory = %q, %v", path, err)
	}
	for _, path := range []string{"", "relative", "~/.mobius"} {
		if _, err := LoadDataDir(lookup(map[string]string{"MOBIUS_DATA_DIR": path})); err == nil {
			t.Errorf("accepted data directory %q", path)
		}
	}
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD", "DB_SSLMODE"} {
		const value = "legacy-secret-value"
		_, err := LoadDataDir(lookup(map[string]string{"MOBIUS_DATA_DIR": root, key: value}))
		if err == nil || !strings.Contains(err.Error(), "cutover") || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), value) {
			t.Errorf("invalid cutover error for %s: %v", key, err)
		}
	}
}
