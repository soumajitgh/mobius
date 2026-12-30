package editor

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/yamux"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

func TestRunTunnelsHTTPThroughYamux(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Got-Path", r.URL.Path)
		w.Header().Set("X-Got-Query", r.URL.RawQuery)
		_, _ = w.Write([]byte("hello-from-openvscode"))
	}))
	defer backend.Close()
	backendAddr := strings.TrimPrefix(backend.URL, "http://")

	serverInR, serverInW := io.Pipe()
	serverOutR, serverOutW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var gotReq protocol.EditorRequest
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, serverInR, serverOutW, Options{
			StartServer: func(ctx context.Context, req protocol.EditorRequest) (string, <-chan error, func(), error) {
				gotReq = req
				exited := make(chan error)
				return backendAddr, exited, func() {}, nil
			},
		})
	}()

	reqBytes, err := json.Marshal(protocol.EditorRequest{
		BasePath: "/web/editor/sess-1",
		Token:    "secret-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := serverInW.Write(append(reqBytes, '\n')); err != nil {
		t.Fatal(err)
	}

	outBuf := bufio.NewReader(serverOutR)
	line, err := outBuf.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read ready line: %v", err)
	}
	var ready protocol.EditorReady
	if err := json.Unmarshal(line, &ready); err != nil {
		t.Fatalf("unmarshal ready: %v", err)
	}
	if !ready.Ready || ready.Error != "" {
		t.Fatalf("unexpected ready response: %+v", ready)
	}
	if gotReq.BasePath != "/web/editor/sess-1" || gotReq.Token != "secret-token" {
		t.Fatalf("unexpected request forwarded to StartServer: %+v", gotReq)
	}

	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	mux, err := yamux.Client(&streamRWC{
		r: outBuf,
		w: serverInW,
		closeFn: func() error {
			_ = serverInW.Close()
			_ = serverOutR.Close()
			return nil
		},
	}, cfg)
	if err != nil {
		t.Fatalf("yamux client: %v", err)
	}
	defer mux.Close()

	httpClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return mux.Open()
			},
		},
	}

	resp, err := httpClient.Get("http://editor.local/web/editor/sess-1/?folder=/workspace")
	if err != nil {
		t.Fatalf("GET over tunnel: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "hello-from-openvscode" {
		t.Fatalf("unexpected response: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Got-Path") != "/web/editor/sess-1/" || resp.Header.Get("X-Got-Query") != "folder=/workspace" {
		t.Fatalf("unexpected forwarded path/query: %q %q", resp.Header.Get("X-Got-Path"), resp.Header.Get("X-Got-Query"))
	}

	_ = mux.Close()
	_ = serverInW.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

func TestSeedDefaultSettings(t *testing.T) {
	dir := t.TempDir()
	machineDir := filepath.Join(dir, "Machine")
	userDir := filepath.Join(dir, "User")

	if err := seedDefaultSettings(machineDir, userDir); err != nil {
		t.Fatalf("seedDefaultSettings: %v", err)
	}
	for _, d := range []string{machineDir, userDir} {
		data, err := os.ReadFile(filepath.Join(d, "settings.json"))
		if err != nil {
			t.Fatalf("read seeded settings in %s: %v", d, err)
		}
		if !strings.Contains(string(data), `"workbench.colorTheme": "Default Dark Modern"`) {
			t.Fatalf("unexpected settings in %s: %q", d, data)
		}
		for _, want := range []string{`"security.workspace.trust.enabled": false`, `"OpenCode"`, `"Claude Code"`, `"Codex"`, `"Antigravity"`} {
			if !strings.Contains(string(data), want) {
				t.Fatalf("settings in %s missing %q", d, want)
			}
		}
	}

	// Existing user customization must not be overwritten.
	custom := `{"workbench.colorTheme": "Default Light Modern"}`
	if err := os.WriteFile(filepath.Join(userDir, "settings.json"), []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := seedDefaultSettings(machineDir, userDir); err != nil {
		t.Fatalf("second seedDefaultSettings: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(userDir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != custom {
		t.Fatalf("user settings overwritten: got %q, want %q", data, custom)
	}
}

func TestPrepareHarnessEnvAllHarnesses(t *testing.T) {
	t.Run("anthropic injects claude, opencode, and git", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "harness")
		env, err := prepareHarnessEnv(&protocol.EditorHarnessEnv{
			Harness:        protocol.HarnessClaude,
			Provider:       "anthropic",
			Model:          "claude-sonnet-4-6",
			Key:            "sk-ant-test",
			OpenCodeConfig: json.RawMessage(`{"providers":{"anthropic":{}}}`),
			ClaudeConfig:   json.RawMessage(`{"settings":{"permissions":{}},"instructions":"be concise"}`),
			Secrets:        map[string]string{"GITHUB_TOKEN": "ghp_test"},
			GitUser:        &protocol.GitIdentity{Name: "Mobius Dev", Email: "dev@mobius.test"},
			GitAuth:        &protocol.GitAuth{Username: "x-access-token", TokenEnv: "GITHUB_TOKEN"},
		}, dir)
		if err != nil {
			t.Fatalf("prepareHarnessEnv: %v", err)
		}
		got := envMap(env)
		for k, want := range map[string]string{
			"MOBIUS_MODEL_KEY":    "sk-ant-test",
			"ANTHROPIC_API_KEY":   "sk-ant-test",
			"ANTHROPIC_MODEL":     "claude-sonnet-4-6",
			"GIT_AUTHOR_NAME":     "Mobius Dev",
			"GIT_AUTHOR_EMAIL":    "dev@mobius.test",
			"GIT_TERMINAL_PROMPT": "0",
			"GITHUB_TOKEN":        "ghp_test",
		} {
			if got[k] != want {
				t.Errorf("env[%s] = %q, want %q", k, got[k], want)
			}
		}
		if _, err := os.Stat(got["OPENCODE_CONFIG"]); err != nil {
			t.Errorf("missing opencode config %q: %v", got["OPENCODE_CONFIG"], err)
		}
		if _, err := os.Stat(filepath.Join(got["CLAUDE_CONFIG_DIR"], ".claude.json")); err != nil {
			t.Errorf("missing claude onboarding state: %v", err)
		}
		if _, err := os.Stat(got["GIT_ASKPASS"]); err != nil {
			t.Errorf("missing git askpass helper %q: %v", got["GIT_ASKPASS"], err)
		}
	})

	t.Run("openai injects codex and opencode", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "harness")
		env, err := prepareHarnessEnv(&protocol.EditorHarnessEnv{
			Harness:        protocol.HarnessCodex,
			Provider:       "openai",
			Model:          "gpt-5.4",
			Key:            "sk-openai-test",
			OpenCodeConfig: json.RawMessage(`{"providers":{"openai":{}}}`),
			CodexConfig:    json.RawMessage(`{"model":"gpt-5.4"}`),
		}, dir)
		if err != nil {
			t.Fatalf("prepareHarnessEnv: %v", err)
		}
		got := envMap(env)
		for k, want := range map[string]string{
			"MOBIUS_MODEL_KEY": "sk-openai-test",
			"CODEX_API_KEY":    "sk-openai-test",
			"OPENAI_API_KEY":   "sk-openai-test",
			"CODEX_CONFIG":     `{"model":"gpt-5.4"}`,
		} {
			if got[k] != want {
				t.Errorf("env[%s] = %q, want %q", k, got[k], want)
			}
		}
		if got["CODEX_HOME"] == "" {
			t.Error("expected CODEX_HOME to be set")
		}
	})
}

func envMap(entries []string) map[string]string {
	out := make(map[string]string, len(entries))
	for _, entry := range entries {
		if k, v, ok := strings.Cut(entry, "="); ok {
			out[k] = v
		}
	}
	return out
}

func TestPrepareHarnessEnvClaudeLogin(t *testing.T) {
	env, err := prepareHarnessEnv(&protocol.EditorHarnessEnv{Provider: "claude-subscription", Login: "personal", LoginHarness: protocol.HarnessClaude}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got := envMap(env)
	if _, key := got["ANTHROPIC_API_KEY"]; key || got["CLAUDE_SECURESTORAGE_CONFIG_DIR"] != protocol.LoginPath {
		t.Fatalf("environment = %v", env)
	}
}

func TestPrepareHarnessEnvAntigravity(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  *protocol.EditorHarnessEnv
	}{
		{"key", &protocol.EditorHarnessEnv{Provider: "gemini", Key: "example"}},
		{"login", &protocol.EditorHarnessEnv{Provider: "antigravity-subscription", Login: "personal", LoginHarness: protocol.HarnessAntigravity}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			harnessDir := t.TempDir()
			var got map[string]string
			for range 2 { // A second editor starts over what a crashed one left.
				env, err := prepareHarnessEnv(tc.env, harnessDir)
				if err != nil {
					t.Fatal(err)
				}
				got = envMap(env)
			}
			dir := filepath.Join(got[antigravityHomeEnv], protocol.AntigravityStateDir)
			settings, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
			token, _ := os.Readlink(filepath.Join(dir, protocol.AntigravityLoginFiles()[0]))
			if tc.env.Key != "" {
				if got["GEMINI_API_KEY"] != "example" || !strings.Contains(string(settings), `"gemini"`) || token != "" {
					t.Errorf("environment = %v, settings %q, sign-in %q", got, settings, token)
				}
			} else if token != filepath.Join(protocol.LoginPath, protocol.AntigravityLoginFiles()[0]) || len(settings) != 0 || got["CLAUDE_CONFIG_DIR"] != "" {
				t.Errorf("environment = %v, settings %q, sign-in %q", got, settings, token)
			}
		})
	}
}

func TestLinkHarnesses(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bin")
	for _, tc := range []struct {
		env    *protocol.EditorHarnessEnv
		claude string
	}{
		{&protocol.EditorHarnessEnv{Versions: map[string]string{"claude": "1.2.3"}}, "/var/lib/mobius-harnesses/claude/1.2.3/bin/claude"},
		{nil, "/usr/local/bin/claude"}, // The next editor replaces the links.
	} {
		if err := linkHarnesses(tc.env, dir); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{"claude": tc.claude, "codex": "/usr/local/bin/codex", "opencode": "/usr/local/bin/opencode"} {
			if got, err := os.Readlink(filepath.Join(dir, name)); err != nil || got != want {
				t.Errorf("%s links to %q, %v; want %q", name, got, err, want)
			}
		}
	}
	script, err := os.ReadFile(filepath.Join(dir, "antigravity"))
	if err != nil || !strings.Contains(string(script), "\nexec /usr/local/bin/antigravity \"$@\"\n") {
		t.Errorf("antigravity command = %q, %v", script, err)
	}
	for _, name := range []string{"claude", "codex", "opencode", "antigravity"} {
		if path := filepath.Join(protocol.EditorDataDir, "bin", name); !strings.Contains(defaultEditorSettings, `"path": "`+path+`"`) {
			t.Errorf("no terminal profile runs %s", path)
		}
	}
	if err := linkHarnesses(&protocol.EditorHarnessEnv{Versions: map[string]string{"codex": "../../x"}}, dir); err == nil {
		t.Error("linked a version outside the harness directory")
	}
}
