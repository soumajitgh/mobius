// Package antigravity signs in to Google accounts with the unmodified
// Antigravity CLI.
//
// It runs `antigravity login` in a sandbox container and passes the code from
// Google's sign-in page to the CLI. Mobius never reads or sends the
// credentials: the CLI writes them to its state directory, and a shell in the
// container copies those files to the connection's login directory. The CLI
// keeps other state beside them, so it cannot use the login directory itself.
package antigravity

import (
	"context"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers/clilogin"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// signInDomains are Google's sign-in hosts.
var signInDomains = []string{"accounts.google.com"}

// Each script gets the login directory as $1, the CLI as $2 and the names of
// the credential files after them.
const (
	stateDir = `set -eu
umask 077
login=$1 cli=$2 state="$HOME/.gemini/antigravity-cli"
shift 2
`
	// saveScript replaces the saved credentials with the CLI's. The first file
	// holds the account's tokens; without it nothing was signed in.
	saveScript = stateDir + `test -s "$state/$1"
for name; do
  if [ -e "$state/$name" ]; then
    cp "$state/$name" "$login/.$name.new"
    mv -f "$login/.$name.new" "$login/$name"
  else
    rm -f "$login/$name"
  fi
done
`
	// signOutScript lets the CLI end the saved sign-in, then deletes it.
	signOutScript = stateDir + `mkdir -p "$state"
for name; do
  if [ -e "$login/$name" ]; then cp "$login/$name" "$state/$name"; fi
done
"$cli" logout
for name; do rm -f "$login/$name"; done
`
)

// CLI signs in to Antigravity with a Google account.
type CLI struct{ clilogin.Runner }

var _ llm.CLILogin = (*CLI)(nil)

func New(root string, sandbox clilogin.Sandbox) *CLI {
	return &CLI{clilogin.New(root, sandbox, "antigravity")}
}

func (c *CLI) SignIn(ctx context.Context, owner uuid.UUID, id string, prompt llm.CodePrompt) error {
	return c.Run(ctx, owner, id, func(exec clilogin.Exec, program, target string) error {
		if err := clilogin.SignIn(ctx, exec, command(program, "login", "--no-browser"), signInDomains, prompt); err != nil {
			return err
		}
		for _, argv := range [][]string{
			command(program, "login", "--status"),
			script(saveScript, target, program),
		} {
			code, err := exec(ctx, argv, nil, io.Discard)
			if err != nil {
				return err
			}
			if code != 0 {
				return llm.ErrCLISignInFailed
			}
		}
		return nil
	})
}

func (c *CLI) SignOut(ctx context.Context, owner uuid.UUID, id string) error {
	return c.Run(ctx, owner, id, func(exec clilogin.Exec, program, target string) error {
		code, err := exec(ctx, script(signOutScript, target, program), nil, io.Discard)
		if err == nil && code != 0 {
			err = errors.New("Antigravity could not sign out")
		}
		return err
	})
}

// command returns the argv that runs program with the CLI's settings. HOME is
// lost with the container.
func command(program string, args ...string) []string {
	return append(append([]string{"env", "HOME=/tmp"}, append(protocol.AntigravityEnv(), program)...), args...)
}

func script(text, target, program string) []string {
	return command("sh", append([]string{"-c", text, "antigravity-login", target, program}, protocol.AntigravityLoginFiles()...)...)
}
