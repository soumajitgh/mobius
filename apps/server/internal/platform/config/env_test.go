package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnvUsesCurrentDirectory(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, ".env"), ""+
		"MOBIUS_DOTENV_LOADED=from-cwd\n"+
		"MOBIUS_DOTENV_OVERRIDE=from-cwd\n"+
		"MOBIUS_DOTENV_EMPTY_ENV=from-cwd\n")

	unsetTestEnv(t, "MOBIUS_DOTENV_LOADED")
	t.Setenv("MOBIUS_DOTENV_OVERRIDE", "from-process")
	t.Setenv("MOBIUS_DOTENV_EMPTY_ENV", "")
	t.Chdir(dir)

	if err := LoadDotEnv(); err != nil {
		t.Fatalf("LoadDotEnv() error = %v", err)
	}

	assertEnvValue(t, "MOBIUS_DOTENV_LOADED", "from-cwd", true)
	assertEnvValue(t, "MOBIUS_DOTENV_OVERRIDE", "from-process", true)
	assertEnvValue(t, "MOBIUS_DOTENV_EMPTY_ENV", "", true)
}

func TestLoadDotEnvServerFallback(t *testing.T) {
	root := t.TempDir()
	serverDir := filepath.Join(root, "apps", "server")
	if err := os.MkdirAll(serverDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(serverDir, "go.mod"), "module example.com/test\n")
	writeTestFile(t, filepath.Join(serverDir, ".env"), ""+
		"MOBIUS_DOTENV_SERVER_ONLY=server-only\n"+
		"MOBIUS_DOTENV_SHARED=from-server\n"+
		"MOBIUS_DOTENV_BLANK_FALLBACK=\n"+
		"MOBIUS_DOTENV_PROC=from-server\n")
	writeTestFile(t, filepath.Join(root, ".env"), ""+
		"MOBIUS_DOTENV_ROOT_ONLY=root-only\n"+
		"MOBIUS_DOTENV_SHARED=from-root\n"+
		"MOBIUS_DOTENV_BLANK_FALLBACK=from-root\n"+
		"MOBIUS_DOTENV_PROC=from-root\n")

	unsetTestEnv(t,
		"MOBIUS_DOTENV_SERVER_ONLY",
		"MOBIUS_DOTENV_ROOT_ONLY",
		"MOBIUS_DOTENV_SHARED",
		"MOBIUS_DOTENV_BLANK_FALLBACK",
	)
	t.Setenv("MOBIUS_DOTENV_PROC", "from-process")
	t.Chdir(serverDir)

	if err := LoadDotEnv(); err != nil {
		t.Fatalf("LoadDotEnv() error = %v", err)
	}

	assertEnvValue(t, "MOBIUS_DOTENV_SERVER_ONLY", "server-only", true)
	assertEnvValue(t, "MOBIUS_DOTENV_ROOT_ONLY", "root-only", true)
	assertEnvValue(t, "MOBIUS_DOTENV_SHARED", "from-server", true)
	assertEnvValue(t, "MOBIUS_DOTENV_BLANK_FALLBACK", "from-root", true)
	assertEnvValue(t, "MOBIUS_DOTENV_PROC", "from-process", true)
}

func TestLoadDotEnvServerWithoutLocalDotEnvUsesRoot(t *testing.T) {
	root := t.TempDir()
	serverDir := filepath.Join(root, "apps", "server")
	if err := os.MkdirAll(serverDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(serverDir, "go.mod"), "module example.com/test\n")
	writeTestFile(t, filepath.Join(root, ".env"), "MOBIUS_DOTENV_ROOT_ONLY=from-root\n")

	unsetTestEnv(t, "MOBIUS_DOTENV_ROOT_ONLY")
	t.Chdir(serverDir)

	if err := LoadDotEnv(); err != nil {
		t.Fatalf("LoadDotEnv() error = %v", err)
	}
	assertEnvValue(t, "MOBIUS_DOTENV_ROOT_ONLY", "from-root", true)
}

func TestLoadDotEnvNoParentFallbackOutsideServer(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".env"), "MOBIUS_DOTENV_PARENT=from-parent\n")

	otherDir := filepath.Join(root, "other")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	serverWithoutMod := filepath.Join(root, "nested", "server")
	if err := os.MkdirAll(serverWithoutMod, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "nested", ".env"), "MOBIUS_DOTENV_PARENT=from-nested\n")

	for _, dir := range []string{otherDir, serverWithoutMod} {
		unsetTestEnv(t, "MOBIUS_DOTENV_PARENT")
		t.Chdir(dir)
		if err := LoadDotEnv(); err != nil {
			t.Fatalf("LoadDotEnv() in %q error = %v", dir, err)
		}
		assertEnvValue(t, "MOBIUS_DOTENV_PARENT", "", false)
	}
}

func TestLoadDotEnvMissingIsIgnored(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := LoadDotEnv(); err != nil {
		t.Fatalf("LoadDotEnv() error = %v", err)
	}
}

func TestLoadDotEnvInvalidFileReturnsError(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, ".env"), "MOBIUS_DOTENV_BAD=\"unterminated\n")

	unsetTestEnv(t, "MOBIUS_DOTENV_BAD")
	t.Chdir(dir)

	if err := LoadDotEnv(); err == nil {
		t.Fatal("LoadDotEnv() expected error for malformed .env, got nil")
	}
	assertEnvValue(t, "MOBIUS_DOTENV_BAD", "", false)
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func unsetTestEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		prev, ok := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if ok {
				_ = os.Setenv(key, prev)
				return
			}
			_ = os.Unsetenv(key)
		})
	}
}

func assertEnvValue(t *testing.T, key, want string, wantOK bool) {
	t.Helper()
	got, ok := os.LookupEnv(key)
	if ok != wantOK || got != want {
		t.Fatalf("os.LookupEnv(%q) = (%q, %v), want (%q, %v)", key, got, ok, want, wantOK)
	}
}
