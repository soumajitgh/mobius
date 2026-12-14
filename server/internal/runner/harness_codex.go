package runner

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

// codexHarness runs the Codex ACP adapter. The adapter reads the session
// configuration from CODEX_CONFIG and logs in with the key in CODEX_API_KEY.
// CODEX_HOME lives in the session's persistent state so session/load can
// resume the conversation after the container restarts.
type codexHarness struct{}

const codexBinary = "/usr/local/bin/codex-acp"

// codexAuthRequest selects the adapter's API key login without a prompt.
const codexAuthRequest = `{"methodId":"api-key"}`

func codexHome(paths sessionPaths) string { return filepath.Join(paths.home(), ".codex") }

func (codexHarness) launch(req protocol.StartRequest, paths sessionPaths, scratch string) ([]string, []string, error) {
	if err := os.MkdirAll(codexHome(paths), 0o700); err != nil {
		return nil, nil, fmt.Errorf("prepare Codex state: %w", err)
	}
	path := os.Getenv("PATH")
	if path == "" {
		path = defaultPath
	}
	env := []string{
		"HOME=" + paths.home(),
		"TMPDIR=" + scratch,
		"PATH=" + path,
		"CODEX_HOME=" + codexHome(paths),
		"CODEX_CONFIG=" + string(req.Config),
		"CODEX_API_KEY=" + req.Key,
		"DEFAULT_AUTH_REQUEST=" + codexAuthRequest,
		// Hide the browser ChatGPT login: the sandbox has no browser.
		"NO_BROWSER=1",
	}
	if req.Agent != "" {
		env = append(env, "INITIAL_AGENT_MODE="+req.Agent)
	}
	extra, err := secretEnv(req, scratch)
	if err != nil {
		return nil, nil, err
	}
	env = append(env, extra...)
	return []string{codexBinary}, env, nil
}

// cleanup removes the login Codex saves in CODEX_HOME: it holds the model
// key, which must stay out of the session's persistent state.
func (codexHarness) cleanup(paths sessionPaths) {
	for _, name := range []string{"auth.json", "auth.json.lock", "auth.lock"} {
		_ = os.Remove(filepath.Join(codexHome(paths), name))
	}
}
