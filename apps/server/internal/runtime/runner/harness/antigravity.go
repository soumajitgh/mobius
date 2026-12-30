package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// antigravity runs the Antigravity CLI's own ACP server. The CLI keeps its
// conversations in the session's persistent home, so session/load can resume
// them after the container restarts, and expects its sign-in beside them.
type antigravity struct{}

const antigravityProgram = "antigravity"

// PrepareAntigravity creates the CLI's state directory in home. With login, it
// links the CLI sign-in mounted at protocol.LoginPath into the directory, so
// that home holds no copy until the CLI refreshes its tokens.
func PrepareAntigravity(home string, login bool) (string, error) {
	dir := filepath.Join(home, protocol.AntigravityStateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("prepare Antigravity state: %w", err)
	}
	if !login {
		return dir, nil
	}
	for _, name := range protocol.AntigravityLoginFiles() {
		if err := os.Symlink(filepath.Join(protocol.LoginPath, name), filepath.Join(dir, name)); err != nil {
			return "", fmt.Errorf("link the Antigravity sign-in: %w", err)
		}
	}
	return dir, nil
}

func (antigravity) Launch(req protocol.StartRequest, home, scratch string) ([]string, []string, error) {
	binary, err := Binary(protocol.HarnessAntigravity, req.HarnessVersion, antigravityProgram)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := antigravityConfig(req)
	if err != nil {
		return nil, nil, err
	}
	if _, err := PrepareAntigravity(home, req.Login != ""); err != nil {
		return nil, nil, err
	}
	path := os.Getenv("PATH")
	if path == "" {
		path = defaultPath
	}
	env := append([]string{"HOME=" + home, "TMPDIR=" + scratch, "PATH=" + path}, protocol.AntigravityEnv()...)
	if req.Login == "" {
		env = append(env, "GEMINI_API_KEY="+req.Key)
	}
	extra, err := secretEnv(req, scratch)
	if err != nil {
		return nil, nil, err
	}
	// A saved secret must not replace the session's credential or, for a Google
	// sign-in, be used instead of it.
	extra = slices.DeleteFunc(extra, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "GEMINI_API_KEY"
	})
	argv := []string{binary, "acp", "--disable-telemetry"}
	if cfg.SkipPermissions {
		argv = append(argv, "--dangerously-skip-permissions")
	}
	return argv, append(env, extra...), nil
}

// Session signs in explicitly: the CLI refuses to open a session before it.
func (antigravity) Session(req protocol.StartRequest) (Session, error) {
	cfg, err := antigravityConfig(req)
	if err != nil {
		return Session{}, err
	}
	s := Session{
		AuthMethod: "gemini-api-key",
		Thinking:   cfg.Thinking,
		// Without eagerMcpServers the model has to search for the browser tools.
		Meta: map[string]any{"antigravity": map[string]any{
			"systemPrompt":    map[string]string{"append": cfg.Instructions},
			"eagerMcpServers": []string{BrowserServer},
		}},
	}
	if req.Login != "" {
		s.AuthMethod = "oauth-personal"
		// The CLI's own message asks for a command to run in a terminal.
		s.AuthError = errors.New("Antigravity could not use its Google sign-in. Reconnect the subscription in Settings")
	}
	return s, nil
}

func antigravityConfig(req protocol.StartRequest) (cfg protocol.AntigravityConfig, err error) {
	if err := json.Unmarshal(req.Config, &cfg); err != nil {
		return cfg, fmt.Errorf("decode Antigravity configuration: %w", err)
	}
	return cfg, nil
}

// Cleanup removes the sign-in and settings, and keeps the conversations.
func (antigravity) Cleanup(home string) {
	dir := filepath.Join(home, protocol.AntigravityStateDir)
	for _, name := range append(protocol.AntigravityLoginFiles(), "antigravity-oauth-token", "settings.json") {
		_ = os.Remove(filepath.Join(dir, name))
	}
}
