// Package clilogintest runs CLI sign-ins against fake programs in tests.
package clilogintest

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers/clilogin"
)

// Install puts a shell script on PATH as the CLI called name.
func Install(t *testing.T, name, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Sandbox runs login commands on this computer.
type Sandbox struct {
	// Home replaces the container's HOME when set.
	Home string
}

func (s Sandbox) RunLogin(_ context.Context, dir string, use func(clilogin.Exec, string) error) error {
	return use(func(ctx context.Context, argv []string, stdin io.Reader, stdout io.Writer) (int, error) {
		if s.Home != "" {
			argv = slices.Clone(argv)
			for i, arg := range argv {
				if strings.HasPrefix(arg, "HOME=") {
					argv[i] = "HOME=" + s.Home
				}
			}
		}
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
