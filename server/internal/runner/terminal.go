package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

// hangupGrace is how long a shell has to exit after its hangup before it and
// what it started are killed.
const hangupGrace = 2 * time.Second

// TerminalOptions describe the shell a terminal runs.
type TerminalOptions struct {
	// Dir is the shell's working directory.
	Dir string
	// Shell is the command, such as bash -l.
	Shell []string
}

// Terminal runs an interactive shell on a pseudo-terminal until stdin closes
// or the shell exits. It reads terminal frames from stdin and copies the
// terminal's output to stdout. When stdin closes the shell gets a hangup,
// and anything still running after a short grace is killed. It returns the
// shell's exit code.
func Terminal(ctx context.Context, stdin io.Reader, stdout io.Writer, opts TerminalOptions) (int, error) {
	adoptOrphans()
	defer reapDescendants()

	cmd := exec.Command(opts.Shell[0], opts.Shell[1:]...)
	cmd.Dir = opts.Dir
	cmd.Env = terminalEnv(os.Environ())
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		return 0, err
	}
	defer tty.Close()

	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()
	output := make(chan struct{})
	go func() {
		// Reading ends with an error once the shell and everything holding
		// the terminal have exited.
		_, _ = io.Copy(stdout, tty)
		close(output)
	}()
	inputDone := make(chan error, 1)
	go func() { inputDone <- readTerminalInput(stdin, tty) }()

	select {
	case <-exited:
		// Let the last output drain before returning.
		select {
		case <-output:
		case <-time.After(500 * time.Millisecond):
		}
	case <-inputDone:
		hangup(cmd, exited)
	case <-ctx.Done():
		hangup(cmd, exited)
	}
	<-exited
	var exit *exec.ExitError
	switch {
	case waitErr == nil:
		return 0, nil
	case errors.As(waitErr, &exit):
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), nil
		}
		return exit.ExitCode(), nil
	}
	return 0, waitErr
}

// readTerminalInput applies frames to the terminal until stdin ends.
func readTerminalInput(stdin io.Reader, tty *os.File) error {
	for {
		kind, payload, err := protocol.ReadTerminalFrame(stdin)
		if err != nil {
			return err
		}
		switch kind {
		case protocol.TerminalInput:
			if _, err := tty.Write(payload); err != nil {
				return err
			}
		case protocol.TerminalResize:
			if cols, rows, ok := protocol.ParseResize(payload); ok {
				_ = pty.Setsize(tty, &pty.Winsize{Cols: cols, Rows: rows})
			}
		}
	}
}

// hangup ends the shell's session as a closed terminal would, then kills
// its process group if it lingers.
func hangup(cmd *exec.Cmd, exited <-chan struct{}) {
	pgid := cmd.Process.Pid
	_ = syscall.Kill(-pgid, syscall.SIGHUP)
	select {
	case <-exited:
	case <-time.After(hangupGrace):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
}

// terminalEnv is the runner's environment with a terminal type and a UTF-8
// locale for programs that draw.
func terminalEnv(env []string) []string {
	out := make([]string, 0, len(env)+3)
	hasLang := false
	for _, kv := range env {
		switch {
		case len(kv) >= 5 && kv[:5] == "TERM=", len(kv) >= 10 && kv[:10] == "COLORTERM=":
			continue
		case len(kv) >= 5 && kv[:5] == "LANG=":
			hasLang = true
		}
		out = append(out, kv)
	}
	out = append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
	if !hasLang {
		out = append(out, "LANG=C.UTF-8")
	}
	return out
}
