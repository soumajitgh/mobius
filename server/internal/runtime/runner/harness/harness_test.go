package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/runtime/protocol"
)

func TestCodexLaunch(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	req := protocol.StartRequest{
		Harness: protocol.HarnessCodex, Model: "gpt-5.5", Agent: "agent-full-access",
		Config: []byte(`{"model":"gpt-5.5"}`), Key: "sk-test",
		Secrets: map[string]string{"GITHUB_TOKEN": "ghp_test", "CODEX_CONFIG": "{}"},
	}
	adapter, err := For(protocol.HarnessCodex)
	if err != nil {
		t.Fatal(err)
	}
	argv, env, err := adapter.Launch(req, home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(argv, []string{"/usr/local/bin/codex-acp"}) {
		t.Fatalf("argv = %v", argv)
	}
	got := map[string][]string{}
	for _, entry := range env {
		k, v, _ := strings.Cut(entry, "=")
		got[k] = append(got[k], v)
	}
	codexDir := filepath.Join(home, ".codex")
	for k, want := range map[string]string{
		"CODEX_HOME":           codexDir,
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
	if info, err := os.Stat(codexDir); err != nil || !info.IsDir() {
		t.Fatalf("CODEX_HOME was not created: %v", err)
	}

	// The login Codex saves holds the key; Cleanup removes it and nothing else.
	for _, name := range []string{"auth.json", "state_5.sqlite"} {
		if err := os.WriteFile(filepath.Join(codexDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	adapter.Cleanup(home)
	if _, err := os.Stat(filepath.Join(codexDir, "auth.json")); !os.IsNotExist(err) {
		t.Fatalf("auth.json survived cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(codexDir, "state_5.sqlite")); err != nil {
		t.Fatalf("cleanup removed conversation state: %v", err)
	}
}

func TestClaudeLaunch(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	req := protocol.StartRequest{
		Harness: protocol.HarnessClaude, Model: "claude-sonnet-5-5", Agent: "bypassPermissions",
		Config: []byte(`{"settings":{"permissions":{"defaultMode":"bypassPermissions"},"promptSuggestionEnabled":false},"instructions":"Stay in /workspace."}`),
		Key:    "sk-ant-test",
		Secrets: map[string]string{
			"GITHUB_TOKEN":      "ghp_test",
			"ANTHROPIC_API_KEY": "sk-ant-override",
			"CLAUDE_CONFIG_DIR": "/evil",
		},
	}
	adapter, err := For(protocol.HarnessClaude)
	if err != nil {
		t.Fatal(err)
	}
	argv, env, err := adapter.Launch(req, home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(argv, []string{"/usr/local/bin/claude-acp"}) {
		t.Fatalf("argv = %v", argv)
	}
	got := map[string][]string{}
	for _, entry := range env {
		k, v, _ := strings.Cut(entry, "=")
		got[k] = append(got[k], v)
	}
	claudeDir := filepath.Join(home, ".claude")
	for k, want := range map[string]string{
		"CLAUDE_CONFIG_DIR":                        claudeDir,
		"CLAUDE_AGENT_ACP_PROTOCOL":                "v1",
		"ANTHROPIC_API_KEY":                        "sk-ant-test",
		"ANTHROPIC_MODEL":                          "claude-sonnet-5-5",
		"NO_BROWSER":                               "1",
		"DISABLE_AUTOUPDATER":                      "1",
		"DISABLE_TELEMETRY":                        "1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
		"GITHUB_TOKEN":                             "ghp_test",
	} {
		if !slices.Equal(got[k], []string{want}) {
			t.Errorf("%s = %q, want [%q]", k, got[k], want)
		}
	}
	settingsData, err := os.ReadFile(filepath.Join(claudeDir, "settings.json"))
	if err != nil || !strings.Contains(string(settingsData), `"bypassPermissions"`) {
		t.Fatalf("settings.json = %q, %v", settingsData, err)
	}
	instructionsData, err := os.ReadFile(filepath.Join(claudeDir, "CLAUDE.md"))
	if err != nil || string(instructionsData) != "Stay in /workspace." {
		t.Fatalf("CLAUDE.md = %q, %v", instructionsData, err)
	}

	// Cleanup removes credentials and generated config files while keeping
	// persisted conversation transcripts under projects/.
	projectsDir := filepath.Join(claudeDir, "projects", "workspace")
	if err := os.MkdirAll(projectsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(projectsDir, "session.jsonl")
	if err := os.WriteFile(transcript, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	creds := filepath.Join(claudeDir, ".credentials.json")
	if err := os.WriteFile(creds, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter.Cleanup(home)
	for _, removed := range []string{creds, filepath.Join(claudeDir, "settings.json"), filepath.Join(claudeDir, "CLAUDE.md")} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Fatalf("%s survived cleanup: %v", removed, err)
		}
	}
	if _, err := os.Stat(transcript); err != nil {
		t.Fatalf("cleanup removed conversation transcript: %v", err)
	}
}

func TestForUnknown(t *testing.T) {
	if _, err := For("unknown"); err == nil {
		t.Fatal("For(unknown) succeeded")
	}
	if h, err := For(""); err != nil || h != (openCode{}) {
		t.Fatalf("For(\"\") = %v, %v, want OpenCode", h, err)
	}
}

func TestSecretEnvAndGitAskPass(t *testing.T) {
	scratch := t.TempDir()
	req := protocol.StartRequest{
		Secrets: map[string]string{
			"GITHUB_TOKEN": "ghp_super_secret_123456",
			"GH_TOKEN":     "ghp_super_secret_123456",
			"CUSTOM_KEY":   "custom_val_9999",
			// Reserved and invalid names must be filtered out.
			"PATH":       "/evil",
			"LD_PRELOAD": "/evil.so",
			"bad-name":   "nope",
		},
		GitUser: &protocol.GitIdentity{
			Name:  "octocat",
			Email: "octocat@users.noreply.github.com",
		},
	}

	env, err := secretEnv(req, scratch)
	if err != nil {
		t.Fatal(err)
	}
	envMap := map[string]string{}
	for _, entry := range env {
		k, v, _ := strings.Cut(entry, "=")
		envMap[k] = v
	}

	if envMap["GITHUB_TOKEN"] != "ghp_super_secret_123456" || envMap["CUSTOM_KEY"] != "custom_val_9999" {
		t.Fatalf("missing expected secrets in env: %v", envMap)
	}
	for _, forbidden := range []string{"PATH", "LD_PRELOAD", "bad-name"} {
		if _, ok := envMap[forbidden]; ok {
			t.Fatalf("forbidden env key %q was injected", forbidden)
		}
	}
	if envMap["GIT_TERMINAL_PROMPT"] != "0" || envMap["GIT_ASKPASS"] == "" {
		t.Fatalf("expected GIT_ASKPASS and GIT_TERMINAL_PROMPT=0, got %v", envMap)
	}
	if envMap["GIT_AUTHOR_NAME"] != "octocat" || envMap["GIT_COMMITTER_EMAIL"] != "octocat@users.noreply.github.com" {
		t.Fatalf("missing GitUser env entries: %v", envMap)
	}

	// Execute the generated git-askpass script for Username and Password prompts.
	askpass := envMap["GIT_ASKPASS"]
	cmdUser := exec.Command(askpass, "Username for 'https://github.com':")
	cmdUser.Env = append([]string{"GITHUB_TOKEN=ghp_super_secret_123456"}, env...)
	userOut, err := cmdUser.Output()
	if err != nil {
		t.Fatalf("run askpass username: %v", err)
	}
	if strings.TrimSpace(string(userOut)) != "x-access-token" {
		t.Fatalf("askpass username = %q, want x-access-token", string(userOut))
	}

	cmdPass := exec.Command(askpass, "Password for 'https://x-access-token@github.com':")
	cmdPass.Env = env
	passOut, err := cmdPass.Output()
	if err != nil {
		t.Fatalf("run askpass password: %v", err)
	}
	if strings.TrimSpace(string(passOut)) != "ghp_super_secret_123456" {
		t.Fatalf("askpass password = %q, want token", string(passOut))
	}
}

func TestSecretEnvCustomProviderGitAskPass(t *testing.T) {
	scratch := t.TempDir()
	req := protocol.StartRequest{
		Secrets: map[string]string{
			"GITLAB_TOKEN": "glpat_provider_secret_99",
		},
		GitAuth: &protocol.GitAuth{
			Username: "oauth2",
			TokenEnv: "GITLAB_TOKEN",
		},
	}
	env, err := secretEnv(req, scratch)
	if err != nil {
		t.Fatal(err)
	}
	var askpass string
	for _, entry := range env {
		if k, v, _ := strings.Cut(entry, "="); k == "GIT_ASKPASS" {
			askpass = v
		}
	}
	if askpass == "" {
		t.Fatal("expected GIT_ASKPASS to be configured for custom provider")
	}

	cmdUser := exec.Command(askpass, "Username for 'https://gitlab.com':")
	cmdUser.Env = env
	userOut, err := cmdUser.Output()
	if err != nil {
		t.Fatalf("run askpass username: %v", err)
	}
	if strings.TrimSpace(string(userOut)) != "oauth2" {
		t.Fatalf("askpass username = %q, want oauth2", string(userOut))
	}

	cmdPass := exec.Command(askpass, "Password for 'https://oauth2@gitlab.com':")
	cmdPass.Env = env
	passOut, err := cmdPass.Output()
	if err != nil {
		t.Fatalf("run askpass password: %v", err)
	}
	if strings.TrimSpace(string(passOut)) != "glpat_provider_secret_99" {
		t.Fatalf("askpass password = %q, want token", string(passOut))
	}
}

func TestClaudeLaunchWithLogin(t *testing.T) {
	adapter, err := For(protocol.HarnessClaude)
	if err != nil {
		t.Fatal(err)
	}
	_, env, err := adapter.Launch(protocol.StartRequest{
		Harness: protocol.HarnessClaude, Model: "claude-opus-5-5", Config: []byte(`{}`), Login: "personal",
		Secrets: map[string]string{"ANTHROPIC_AUTH_TOKEN": "other", "CLAUDE_CODE_OAUTH_TOKEN": "other", "GITHUB_TOKEN": "ghp_test"},
	}, filepath.Join(t.TempDir(), "home"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"CLAUDE_SECURESTORAGE_CONFIG_DIR=" + protocol.LoginPath, "GITHUB_TOKEN=ghp_test"} {
		if !slices.Contains(env, want) {
			t.Errorf("environment lacks %s", want)
		}
	}
	// Claude Code prefers any of these over its own sign-in.
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name == "ANTHROPIC_API_KEY" || name == "ANTHROPIC_AUTH_TOKEN" || name == "CLAUDE_CODE_OAUTH_TOKEN" {
			t.Errorf("environment sets %s", name)
		}
	}
}

func TestBinary(t *testing.T) {
	for _, tc := range []struct{ kind, version, name, want string }{
		{protocol.HarnessCodex, "", "codex-acp", "/usr/local/bin/codex-acp"},
		{protocol.HarnessCodex, "2.18.0", "codex-acp", "/var/lib/mobius-harnesses/codex/2.18.0/bin/codex-acp"},
		{protocol.HarnessCodex, "../claude", "codex-acp", ""},
		{protocol.HarnessCodex, "2..18", "codex-acp", ""},
		{"../codex", "2.18.0", "codex-acp", ""},
	} {
		got, err := Binary(tc.kind, tc.version, tc.name)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("Binary(%q, %q, %q) = %q, %v; want %q", tc.kind, tc.version, tc.name, got, err, tc.want)
		}
	}
	for _, kind := range []string{protocol.HarnessOpenCode, protocol.HarnessCodex, protocol.HarnessClaude} {
		adapter, err := For(kind)
		if err != nil {
			t.Fatal(err)
		}
		argv, _, err := adapter.Launch(protocol.StartRequest{Harness: kind, HarnessVersion: "1.2.3", Config: []byte(`{}`)}, t.TempDir(), t.TempDir())
		if err != nil || !strings.HasPrefix(argv[0], "/var/lib/mobius-harnesses/"+kind+"/1.2.3/bin/") {
			t.Errorf("%s launches %v, %v", kind, argv, err)
		}
	}
}
