package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/secretstore"
)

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

// SecretValues returns every secret value carried by req that must be masked
// from events the runner emits.
func SecretValues(req protocol.StartRequest) []string {
	vals := make([]string, 0, 1+len(req.Secrets)+len(req.Redact))
	if req.Key != "" {
		vals = append(vals, req.Key)
	}
	for _, v := range req.Secrets {
		if v != "" {
			vals = append(vals, v)
		}
	}
	vals = append(vals, req.Redact...)
	return vals
}
