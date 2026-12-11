package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/secretstore"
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

// gitAskPassScript supplies Git HTTPS credentials from GITHUB_TOKEN or GH_TOKEN
// without writing the token to .git/config or remote URLs.
const gitAskPassScript = `#!/bin/sh
case "$1" in
  *Username*|*username*)
    printf '%s\n' "x-access-token"
    ;;
  *)
    printf '%s\n' "${GITHUB_TOKEN:-$GH_TOKEN}"
    ;;
esac
`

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
	extra, err := secretEnv(req, scratch)
	if err != nil {
		return nil, nil, err
	}
	env = append(env, extra...)
	return []string{openCodeBinary, "acp"}, env, nil
}

// secretEnv builds environment entries for resolved secrets, an ephemeral
// GIT_ASKPASS helper when a GitHub token is present, and optional Git author
// identity. Invalid or reserved secret names are skipped as defense-in-depth.
func secretEnv(req protocol.StartRequest, scratch string) ([]string, error) {
	var env []string
	if len(req.Secrets) > 0 {
		names := make([]string, 0, len(req.Secrets))
		for k := range req.Secrets {
			names = append(names, k)
		}
		slices.Sort(names)
		for _, k := range names {
			if secretstore.ValidateName(k) != nil {
				continue
			}
			v := req.Secrets[k]
			if secretstore.ValidateValue(v) != nil {
				continue
			}
			env = append(env, k+"="+v)
		}
	}
	if req.Secrets["GITHUB_TOKEN"] != "" || req.Secrets["GH_TOKEN"] != "" {
		askpass := filepath.Join(scratch, "git-askpass.sh")
		if err := os.WriteFile(askpass, []byte(gitAskPassScript), 0o700); err != nil {
			return nil, fmt.Errorf("write git askpass helper: %w", err)
		}
		env = append(env,
			"GIT_ASKPASS="+askpass,
			"GIT_TERMINAL_PROMPT=0",
		)
	}
	if req.GitUser != nil {
		if req.GitUser.Name != "" {
			env = append(env,
				"GIT_AUTHOR_NAME="+req.GitUser.Name,
				"GIT_COMMITTER_NAME="+req.GitUser.Name,
			)
		}
		if req.GitUser.Email != "" {
			env = append(env,
				"GIT_AUTHOR_EMAIL="+req.GitUser.Email,
				"GIT_COMMITTER_EMAIL="+req.GitUser.Email,
			)
		}
	}
	return env, nil
}
