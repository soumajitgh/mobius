package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// claude runs the Claude Code ACP adapter. The adapter reads user settings
// and instructions from CLAUDE_CONFIG_DIR and authenticates with
// ANTHROPIC_API_KEY, or with the CLI sign-in mounted at protocol.LoginPath,
// which sessions of one account share. CLAUDE_CONFIG_DIR lives in the session's persistent home
// so session/load can resume conversations stored under projects/ after the
// container restarts.
type claude struct{}

const claudeProgram = "claude-acp"

type claudeConfig struct {
	Settings     json.RawMessage `json:"settings"`
	Instructions string          `json:"instructions,omitempty"`
}

func claudeConfigDir(home string) string { return filepath.Join(home, ".claude") }

func (claude) Launch(req protocol.StartRequest, home, scratch string) ([]string, []string, error) {
	binary, err := Binary(protocol.HarnessClaude, req.HarnessVersion, claudeProgram)
	if err != nil {
		return nil, nil, err
	}
	var cfg claudeConfig
	if err := json.Unmarshal(req.Config, &cfg); err != nil {
		return nil, nil, fmt.Errorf("decode Claude configuration: %w", err)
	}
	dir := claudeConfigDir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("prepare Claude state: %w", err)
	}
	settings := cfg.Settings
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), settings, 0o600); err != nil {
		return nil, nil, fmt.Errorf("write Claude settings: %w", err)
	}
	instructionsPath := filepath.Join(dir, "CLAUDE.md")
	if cfg.Instructions != "" {
		if err := os.WriteFile(instructionsPath, []byte(cfg.Instructions), 0o600); err != nil {
			return nil, nil, fmt.Errorf("write Claude instructions: %w", err)
		}
	} else {
		_ = os.Remove(instructionsPath)
	}

	path := os.Getenv("PATH")
	if path == "" {
		path = defaultPath
	}
	env := []string{
		"HOME=" + home,
		"TMPDIR=" + scratch,
		"PATH=" + path,
		"CLAUDE_CONFIG_DIR=" + dir,
		"CLAUDE_AGENT_ACP_PROTOCOL=v1",
		"ANTHROPIC_MODEL=" + req.Model,
		// Hide browser login and keep the sandbox quiet.
		"NO_BROWSER=1",
		"DISABLE_AUTOUPDATER=1",
		"DISABLE_TELEMETRY=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	}
	extra, err := secretEnv(req, scratch)
	if err != nil {
		return nil, nil, err
	}
	if req.Login == "" {
		env = append(env, "ANTHROPIC_API_KEY="+req.Key)
	} else {
		env = append(env, "CLAUDE_SECURESTORAGE_CONFIG_DIR="+protocol.LoginPath)
		// Claude Code prefers these over its sign-in.
		extra = slices.DeleteFunc(extra, func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			return name == "ANTHROPIC_AUTH_TOKEN" || name == "CLAUDE_CODE_OAUTH_TOKEN"
		})
	}
	env = append(env, extra...)
	return []string{binary}, env, nil
}

// Cleanup removes ephemeral settings, instructions, and any credentials file
// Claude writes in CLAUDE_CONFIG_DIR while keeping projects/ for session/load.
func (claude) Cleanup(home string) {
	dir := claudeConfigDir(home)
	for _, name := range []string{".credentials.json", "credentials.json", ".credentials.json.lock", "settings.json", "CLAUDE.md"} {
		_ = os.Remove(filepath.Join(dir, name))
	}
}
