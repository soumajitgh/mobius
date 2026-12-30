package harness

import (
	"os"
	"path/filepath"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// openCode runs `opencode acp` with the configuration in a file and the key in
// the environment.
type openCode struct{}

const openCodeProgram = "opencode"

func (openCode) Launch(req protocol.StartRequest, home, scratch string) ([]string, []string, error) {
	binary, err := Binary(protocol.HarnessOpenCode, req.HarnessVersion, openCodeProgram)
	if err != nil {
		return nil, nil, err
	}
	configPath := filepath.Join(scratch, "opencode.json")
	if err := os.WriteFile(configPath, req.Config, 0o600); err != nil {
		return nil, nil, err
	}
	path := os.Getenv("PATH")
	if path == "" {
		path = defaultPath
	}
	env := append(openCodeEnv(home, scratch, path),
		"OPENCODE_CONFIG="+configPath,
		"MOBIUS_MODEL_KEY="+req.Key,
	)
	extra, err := secretEnv(req, scratch)
	if err != nil {
		return nil, nil, err
	}
	env = append(env, extra...)
	return openCodeCommand(binary), env, nil
}

// OpenCodeProbe returns the argv and environment that start OpenCode with no
// configuration, model or key, as the health mode does. state holds its home
// and temporary files.
func OpenCodeProbe(state string) (argv, env []string) {
	return openCodeCommand(protocol.HarnessBinary(protocol.HarnessOpenCode, "", openCodeProgram)), openCodeEnv(state, state, probePath)
}

// probePath is the PATH of the OpenCode the health mode starts.
const probePath = "/usr/local/bin:/usr/bin:/bin"

func openCodeCommand(binary string) []string { return []string{binary, "acp"} }

// openCodeEnv is the environment every OpenCode run gets.
func openCodeEnv(home, tmp, path string) []string {
	return []string{
		"HOME=" + home,
		"TMPDIR=" + tmp,
		"PATH=" + path,
		"BUN_RUNTIME_TRANSPILER_CACHE_PATH=0",
	}
}

func (openCode) Cleanup(string) {}
