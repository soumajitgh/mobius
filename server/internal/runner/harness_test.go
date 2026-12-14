package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

func TestCodexLaunch(t *testing.T) {
	state := t.TempDir()
	paths := sessionPaths{ID: "abcdefghijkl", Workspace: protocol.WorkspaceRoot, State: state}
	req := protocol.StartRequest{
		Harness: protocol.HarnessCodex, Model: "gpt-5.5", Agent: "agent-full-access",
		Config: []byte(`{"model":"gpt-5.5"}`), Key: "sk-test",
		Secrets: map[string]string{"GITHUB_TOKEN": "ghp_test", "CODEX_CONFIG": "{}"},
	}
	adapter, err := harnessFor(protocol.HarnessCodex)
	if err != nil {
		t.Fatal(err)
	}
	argv, env, err := adapter.launch(req, paths, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(argv, []string{codexBinary}) {
		t.Fatalf("argv = %v", argv)
	}
	got := map[string][]string{}
	for _, entry := range env {
		k, v, _ := strings.Cut(entry, "=")
		got[k] = append(got[k], v)
	}
	home := filepath.Join(state, "home", ".codex")
	for k, want := range map[string]string{
		"CODEX_HOME":           home,
		"CODEX_CONFIG":         `{"model":"gpt-5.5"}`,
		"CODEX_API_KEY":        "sk-test",
		"DEFAULT_AUTH_REQUEST": codexAuthRequest,
		"INITIAL_AGENT_MODE":   "agent-full-access",
		"NO_BROWSER":           "1",
		"GITHUB_TOKEN":         "ghp_test",
	} {
		// A reserved secret name must not add a second value.
		if !slices.Equal(got[k], []string{want}) {
			t.Errorf("%s = %q, want [%q]", k, got[k], want)
		}
	}
	if info, err := os.Stat(home); err != nil || !info.IsDir() {
		t.Fatalf("CODEX_HOME was not created: %v", err)
	}

	// The login Codex saves holds the key; cleanup removes it and nothing else.
	for _, name := range []string{"auth.json", "state_5.sqlite"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	adapter.cleanup(paths)
	if _, err := os.Stat(filepath.Join(home, "auth.json")); !os.IsNotExist(err) {
		t.Fatalf("auth.json survived cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "state_5.sqlite")); err != nil {
		t.Fatalf("cleanup removed conversation state: %v", err)
	}
}

func TestHarnessForUnknown(t *testing.T) {
	if _, err := harnessFor("claude"); err == nil {
		t.Fatal("harnessFor(claude) succeeded")
	}
	if h, err := harnessFor(""); err != nil || h != (openCodeHarness{}) {
		t.Fatalf("harnessFor(\"\") = %v, %v, want OpenCode", h, err)
	}
}
