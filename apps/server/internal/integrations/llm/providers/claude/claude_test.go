package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers/clilogin/clilogintest"
)

// fakeCLI behaves as Claude Code does: it prints a link, reads one code, and
// keeps the sign-in in CLAUDE_SECURESTORAGE_CONFIG_DIR.
const fakeCLI = `#!/bin/sh
file="$CLAUDE_SECURESTORAGE_CONFIG_DIR/.credentials.json"
case "$1 $2" in
"auth login")
	[ "$3" = --claudeai ] || exit 2
	[ -n "$FAKE_EXIT" ] && exit 1
	printf 'Opening browser. Help: https://example.com/help\n\033[1mhttps://claude.ai/oauth/auth'
	sleep 0.05
	printf 'orize?state=x\033[0m\nPaste code here if prompted > '
	read -r code || exit 1
	[ "$code" = good-code ] || exit 1
	echo signed-in > "$file" ;;
"auth status")
	[ -f "$file" ] || { echo '{"loggedIn":false,"authMethod":"none"}'; exit 1; }
	echo '{"loggedIn":true,"authMethod":"claude.ai"}' ;;
"auth logout") rm -f "$file" ;;
*) exit 2 ;;
esac
`

func newCLI(t *testing.T) *CLI {
	t.Helper()
	clilogintest.Install(t, "claude", fakeCLI)
	return New(filepath.Join(t.TempDir(), "claude"), clilogintest.Sandbox{})
}

func TestSignInAndOut(t *testing.T) {
	cli, owner := newCLI(t), uuid.New()
	var link string
	err := cli.SignIn(t.Context(), owner, "personal", func(_ context.Context, url string) (string, error) {
		link = url
		return "good-code", nil
	})
	if err != nil || link != "https://claude.ai/oauth/authorize?state=x" {
		t.Fatalf("sign-in link %q: %v", link, err)
	}
	dir, err := cli.LoginDir(owner, "personal")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("login directory = %v, %v", info, err)
	}
	credentials := filepath.Join(dir, ".credentials.json")
	if _, err := os.Stat(credentials); err != nil {
		t.Fatal(err)
	}
	if err := cli.SignOut(t.Context(), owner, "personal"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(credentials); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credentials after sign-out: %v", err)
	}
	if err := cli.Remove(owner, "personal"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("login directory after removal: %v", err)
	}
}

func TestSignInFailures(t *testing.T) {
	answer := func(code string) llm.CodePrompt {
		return func(context.Context, string) (string, error) { return code, nil }
	}
	for name, code := range map[string]string{"rejected": "wrong-code", "blank": "", "two lines": "good-code\nmore"} {
		t.Run(name, func(t *testing.T) {
			if err := newCLI(t).SignIn(t.Context(), uuid.New(), "personal", answer(code)); !errors.Is(err, llm.ErrCLISignInFailed) {
				t.Fatalf("error = %v", err)
			}
		})
	}
	t.Run("stops before a link", func(t *testing.T) {
		cli := newCLI(t)
		t.Setenv("FAKE_EXIT", "1")
		if err := cli.SignIn(t.Context(), uuid.New(), "personal", answer("good-code")); !errors.Is(err, llm.ErrCLISignInFailed) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		err := newCLI(t).SignIn(ctx, uuid.New(), "personal", func(ctx context.Context, _ string) (string, error) {
			cancel()
			<-ctx.Done()
			return "", ctx.Err()
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
	})
}
