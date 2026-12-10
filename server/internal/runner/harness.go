package runner

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

// harnessAdapter knows how to start one ACP harness for a session: which
// program to run, and how to hand it the configuration and the credential.
// Everything after the start is plain ACP and the same for every harness.
//
// To add a harness such as Codex or Claude Code, implement this, register it
// in harnesses, install the program in the sandbox base image, and add the
// matching server-side adapter that builds its StartRequest.
type harnessAdapter interface {
	// launch writes what the harness reads into scratch, a private directory
	// removed when the host exits, and returns the ACP server's argv and
	// environment.
	launch(req protocol.StartRequest, paths sessionPaths, scratch string) (argv, env []string, err error)
}

var harnesses = map[string]harnessAdapter{
	protocol.HarnessOpenCode: openCodeHarness{},
}

func harnessFor(name string) (harnessAdapter, error) {
	if name == "" {
		name = protocol.HarnessOpenCode
	}
	h, ok := harnesses[name]
	if !ok {
		return nil, fmt.Errorf("this runner cannot start the %q harness", name)
	}
	return h, nil
}

// openCodeHarness runs `opencode acp` with the configuration in a file and
// the key in the environment.
type openCodeHarness struct{}

const openCodeBinary = "/usr/local/bin/opencode"

func (openCodeHarness) launch(req protocol.StartRequest, paths sessionPaths, scratch string) ([]string, []string, error) {
	configPath := filepath.Join(scratch, "opencode.json")
	if err := os.WriteFile(configPath, req.Config, 0o600); err != nil {
		return nil, nil, err
	}
	path := os.Getenv("PATH")
	if path == "" {
		path = defaultPath
	}
	env := []string{
		"HOME=" + paths.home(),
		"TMPDIR=" + scratch,
		"PATH=" + path,
		"OPENCODE_CONFIG=" + configPath,
		"MOBIUS_MODEL_KEY=" + req.Key,
		"BUN_RUNTIME_TRANSPILER_CACHE_PATH=0",
	}
	return []string{openCodeBinary, "acp"}, env, nil
}
