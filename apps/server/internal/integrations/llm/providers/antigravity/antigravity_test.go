package antigravity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers/clilogin/clilogintest"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// fakeCLI behaves as the Antigravity CLI does: it prints a link, reads one
// code, and keeps the sign-in and other state under HOME.
const fakeCLI = `#!/bin/sh
state="$HOME/.gemini/antigravity-cli"
token="$state/antigravity-oauth-token-unified"
[ "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" = 1 ] || exit 2
case "$*" in
"login --no-browser")
	mkdir -p "$state"
	echo cache > "$state/settings.json"
	printf 'Open https://antigravity.google/help or\nhttps://accounts.google.com/o/oauth2/auth?state=x\n\nPress Enter: '
	read -r code || exit 1
	case "$code" in
	good-code) echo signed-in > "$token"; echo session > "$token-session" ;;
	no-token) ;;
	*) exit 1 ;;
	esac ;;
"login --status") [ -z "$FAKE_SIGNED_OUT" ] ;;
logout)
	[ -n "$FAKE_LOGOUT_FAILS" ] && exit 1
	cat "$token" > "$HOME/logged-out"
	rm -f "$token" "$token-session" ;;
*) exit 2 ;;
esac
`

// newCLI returns a CLI whose container HOME is home instead of /tmp.
func newCLI(t *testing.T) (cli *CLI, home string) {
	t.Helper()
	home = t.TempDir()
	clilogintest.Install(t, "antigravity", fakeCLI)
	return New(filepath.Join(t.TempDir(), "antigravity"), clilogintest.Sandbox{Home: home}), home
}

func answer(code string) llm.CodePrompt {
	return func(context.Context, string) (string, error) { return code, nil }
}

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, %v", e.Name(), info.Mode(), err)
		}
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

func TestSignInAndOut(t *testing.T) {
	cli, home := newCLI(t)
	owner := uuid.New()
	var link string
	err := cli.SignIn(t.Context(), owner, "personal", func(_ context.Context, url string) (string, error) {
		link = url
		return "good-code", nil
	})
	if err != nil || link != "https://accounts.google.com/o/oauth2/auth?state=x" {
		t.Fatalf("sign-in link %q: %v", link, err)
	}
	dir, err := cli.LoginDir(owner, "personal")
	if err != nil {
		t.Fatal(err)
	}
	// Only the credentials are kept, not the CLI's other state.
	if got := names(t, dir); got != strings.Join(protocol.AntigravityLoginFiles(), " ") {
		t.Fatalf("login directory holds %q", got)
	}

	// Signing out runs in a new container, which has only the saved files.
	if err := os.RemoveAll(filepath.Join(home, ".gemini")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_LOGOUT_FAILS", "1")
	if err := cli.SignOut(t.Context(), owner, "personal"); err == nil || names(t, dir) == "" {
		t.Fatalf("a failed sign-out deleted the credentials: %v", err)
	}
	t.Setenv("FAKE_LOGOUT_FAILS", "")
	if err := cli.SignOut(t.Context(), owner, "personal"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(home, "logged-out")); err != nil || string(data) != "signed-in\n" {
		t.Fatalf("the CLI signed out %q, %v", data, err)
	}
	if got := names(t, dir); got != "" {
		t.Fatalf("login directory after sign-out holds %q", got)
	}
}

func TestSignInFailures(t *testing.T) {
	for name, code := range map[string]string{"rejected": "wrong-code", "no credentials": "no-token"} {
		t.Run(name, func(t *testing.T) {
			cli, _ := newCLI(t)
			if err := cli.SignIn(t.Context(), uuid.New(), "personal", answer(code)); !errors.Is(err, llm.ErrCLISignInFailed) {
				t.Fatalf("error = %v", err)
			}
		})
	}
	t.Run("signed out afterwards", func(t *testing.T) {
		cli, _ := newCLI(t)
		t.Setenv("FAKE_SIGNED_OUT", "1")
		if err := cli.SignIn(t.Context(), uuid.New(), "personal", answer("good-code")); !errors.Is(err, llm.ErrCLISignInFailed) {
			t.Fatalf("error = %v", err)
		}
	})
}
