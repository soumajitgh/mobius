package claude

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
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

// localSandbox runs login commands on this computer.
type localSandbox struct{ path string }

func (s localSandbox) RunLogin(_ context.Context, dir string, use func(Exec, string) error) error {
	return use(func(ctx context.Context, argv []string, stdin io.Reader, stdout io.Writer) (int, error) {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Stdout = stdout
		if stdin != nil {
			pipe, err := cmd.StdinPipe()
			if err != nil {
				return 0, err
			}
			go func() { _, _ = io.Copy(pipe, stdin); _ = pipe.Close() }()
		}
		err := cmd.Run()
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
			return exit.ExitCode(), nil
		}
		return 0, err
	}, dir)
}

func newCLI(t *testing.T) *CLI {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeCLI), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return New(filepath.Join(t.TempDir(), "claude"), localSandbox{})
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
			if err := newCLI(t).SignIn(t.Context(), uuid.New(), "personal", answer(code)); !errors.Is(err, llm.ErrClaudeSignInFailed) {
				t.Fatalf("error = %v", err)
			}
		})
	}
	t.Run("stops before a link", func(t *testing.T) {
		cli := newCLI(t)
		t.Setenv("FAKE_EXIT", "1")
		if err := cli.SignIn(t.Context(), uuid.New(), "personal", answer("good-code")); !errors.Is(err, llm.ErrClaudeSignInFailed) {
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

func TestValidLink(t *testing.T) {
	for link, want := range map[string]bool{
		"https://claude.ai/oauth/authorize?x=1": true,
		"https://platform.claude.com/oauth":     true,
		"http://claude.ai/oauth":                false,
		"https://claude.ai.example.com/oauth":   false,
		"https://notclaude.ai/oauth":            false,
		"https://user@claude.ai/oauth":          false,
		"https://claude.ai:8443/oauth":          false,
	} {
		if got := validLink(link); got != want {
			t.Errorf("validLink(%q) = %v", link, got)
		}
	}
}
