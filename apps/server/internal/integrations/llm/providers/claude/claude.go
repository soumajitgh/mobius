// Package claude signs in to Claude plans with the unmodified Claude Code CLI.
//
// It runs `claude auth login` in a sandbox container and passes the one-time
// code from claude.ai to the CLI. Mobius never reads, stores or sends the
// credentials: the CLI keeps them in the connection's login directory, and
// success is the CLI's exit code plus `claude auth status`.
package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers/clilogin"
)

// signInDomains are Anthropic's sign-in hosts.
var signInDomains = []string{"claude.ai", "claude.com", "anthropic.com"}

// CLI signs in to Claude subscriptions.
type CLI struct{ clilogin.Runner }

var _ llm.CLILogin = (*CLI)(nil)

func New(root string, sandbox clilogin.Sandbox) *CLI {
	return &CLI{clilogin.New(root, sandbox, "claude")}
}

func (c *CLI) SignIn(ctx context.Context, owner uuid.UUID, id string, prompt llm.CodePrompt) error {
	return c.Run(ctx, owner, id, func(exec clilogin.Exec, program, target string) error {
		if err := clilogin.SignIn(ctx, exec, command(program, target, "auth", "login", "--claudeai"), signInDomains, prompt); err != nil {
			return err
		}
		var status bytes.Buffer
		code, err := exec(ctx, command(program, target, "auth", "status", "--json"), nil, &status)
		if err != nil {
			return err
		}
		var account struct {
			LoggedIn   bool   `json:"loggedIn"`
			AuthMethod string `json:"authMethod"`
		}
		if code != 0 || json.Unmarshal(status.Bytes(), &account) != nil || !account.LoggedIn || account.AuthMethod != "claude.ai" {
			return llm.ErrCLISignInFailed
		}
		return nil
	})
}

func (c *CLI) SignOut(ctx context.Context, owner uuid.UUID, id string) error {
	return c.Run(ctx, owner, id, func(exec clilogin.Exec, program, target string) error {
		code, err := exec(ctx, command(program, target, "auth", "logout"), nil, io.Discard)
		if err == nil && code != 0 {
			err = errors.New("Claude Code could not sign out")
		}
		return err
	})
}

// command returns the argv that runs the CLI against the login directory. Only
// the credentials go there; the CLI's other state is lost with the container.
func command(program, target string, args ...string) []string {
	return append([]string{
		"env", "HOME=/tmp", "CLAUDE_CONFIG_DIR=/tmp/claude", "CLAUDE_SECURESTORAGE_CONFIG_DIR=" + target,
		"BROWSER=true", "DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1", program,
	}, args...)
}
