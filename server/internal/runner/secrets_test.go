package runner

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/secretstore"
)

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

func TestEmitterRedactsSecrets(t *testing.T) {
	var buf bytes.Buffer
	out := &emitter{enc: json.NewEncoder(&buf)}
	out.setRedactor(secretstore.NewRedactor("sk-model-secret-1111", "ghp_token_secret_2222"))

	out.emit(protocol.Event{
		Type:  protocol.EventToolCall,
		Error: "auth failed with sk-model-secret-1111",
		Text:  "pushed using ghp_token_secret_2222",
		Tool: &protocol.ToolCall{
			Title:     "git push ghp_token_secret_2222",
			Locations: []string{"/tmp/ghp_token_secret_2222"},
			Content: []protocol.ToolContent{
				{Type: "terminal", Text: "GITHUB_TOKEN=ghp_token_secret_2222"},
				{Type: "diff", Path: "a.txt", OldText: "sk-model-secret-1111", NewText: "ghp_token_secret_2222"},
			},
		},
		Plan: []protocol.PlanEntry{
			{Content: "use ghp_token_secret_2222"},
		},
	})

	raw := buf.String()
	if strings.Contains(raw, "sk-model-secret-1111") || strings.Contains(raw, "ghp_token_secret_2222") {
		t.Fatalf("emitted event leaked secret:\n%s", raw)
	}
	if !strings.Contains(raw, secretstore.Redacted) {
		t.Fatalf("expected %s marker in output:\n%s", secretstore.Redacted, raw)
	}
}
