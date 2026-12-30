package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// gitAskPassScript supplies Git HTTPS credentials from the configured provider
// token environment variable without writing the token to .git/config or remote URLs.
const gitAskPassScript = `#!/bin/sh
case "$1" in
  *Username*|*username*)
    printf '%s\n' "${MOBIUS_GIT_AUTH_USER:-x-access-token}"
    ;;
  *)
    if [ -n "${MOBIUS_GIT_TOKEN_ENV:-}" ]; then
      printenv "$MOBIUS_GIT_TOKEN_ENV" 2>/dev/null || printf '\n'
    else
      printf '%s\n' "${GITHUB_TOKEN:-$GH_TOKEN}"
    fi
    ;;
esac
`

// resolveGitAuth determines the GIT_ASKPASS username and token variable for
// req. When req.GitAuth is set, it uses the provider's credentials; otherwise
// it falls back to GITHUB_TOKEN / GH_TOKEN for backwards compatibility.
func resolveGitAuth(req protocol.StartRequest) (user, tokenEnv string, ok bool) {
	if req.GitAuth != nil && req.GitAuth.TokenEnv != "" {
		if secretstore.ValidateName(req.GitAuth.TokenEnv) == nil && req.Secrets[req.GitAuth.TokenEnv] != "" {
			user = strings.TrimSpace(req.GitAuth.Username)
			if strings.ContainsFunc(user, unicode.IsControl) {
				user = ""
			}
			return user, req.GitAuth.TokenEnv, true
		}
	}
	if req.Secrets["GITHUB_TOKEN"] != "" {
		return "x-access-token", "GITHUB_TOKEN", true
	}
	if req.Secrets["GH_TOKEN"] != "" {
		return "x-access-token", "GH_TOKEN", true
	}
	return "", "", false
}

// SecretEnv builds environment entries for resolved secrets, an ephemeral
// GIT_ASKPASS helper when a Git provider token is present, and optional Git
// author identity.
func SecretEnv(req protocol.StartRequest, scratch string) ([]string, error) {
	return secretEnv(req, scratch)
}

// secretEnv builds environment entries for resolved secrets, an ephemeral
// GIT_ASKPASS helper when a Git provider token is present, and optional Git
// author identity. Invalid or reserved secret names are skipped as defense-in-depth.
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
	if authUser, tokenEnv, ok := resolveGitAuth(req); ok {
		askpass := filepath.Join(scratch, "git-askpass.sh")
		if err := os.WriteFile(askpass, []byte(gitAskPassScript), 0o700); err != nil {
			return nil, fmt.Errorf("write git askpass helper: %w", err)
		}
		env = append(env,
			"GIT_ASKPASS="+askpass,
			"GIT_TERMINAL_PROMPT=0",
			"MOBIUS_GIT_AUTH_USER="+authUser,
			"MOBIUS_GIT_TOKEN_ENV="+tokenEnv,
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
