// Package terminal runs an interactive shell on a pseudo-terminal for a
// session's web terminal.
package terminal

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/proc"
	"golang.org/x/sys/unix"
)

const (
	// hangupGrace is how long a shell has to exit after its hangup before
	// it and what it started are killed.
	hangupGrace = 2 * time.Second
	// titleInterval is how often the terminal's foreground program is
	// checked.
	titleInterval = 300 * time.Millisecond
)

// Options describe the shell a terminal runs.
type Options struct {
	// Dir is the shell's working directory.
	Dir string
	// Shell is the command, such as bash -l.
	Shell []string
}

// Run runs an interactive shell on a pseudo-terminal until stdin closes or
// the shell exits. It reads input and resize frames from stdin, and writes
// the terminal's output to stdout as output frames, with a title frame
// whenever the program in the foreground changes. When stdin closes the
// shell gets a hangup, and anything still running after a short grace is
// killed. It returns the shell's exit code.
func Run(ctx context.Context, stdin io.Reader, stdout io.Writer, opts Options) (int, error) {
	proc.AdoptOrphans()
	defer proc.ReapDescendants()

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
	out := &frameWriter{w: stdout}
	output := make(chan struct{})
	go func() {
		// Reading ends with an error once the shell and everything holding
		// the terminal have exited.
		buf := make([]byte, 32<<10)
		for {
			n, err := tty.Read(buf)
			if n > 0 && out.write(protocol.TerminalOutput, buf[:n]) != nil {
				break
			}
			if err != nil {
				break
			}
		}
		close(output)
	}()
	go reportTitles(tty, out, exited)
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

// frameWriter writes whole frames from several goroutines.
type frameWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (f *frameWriter) write(kind byte, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return protocol.WriteTerminalFrame(f.w, kind, payload)
}

// reportTitles names the terminal's foreground program whenever it changes,
// until the shell exits.
func reportTitles(tty *os.File, out *frameWriter, exited <-chan struct{}) {
	// Fd would put the terminal in blocking mode, so closing it could no
	// longer end the output reader; Control leaves it alone.
	conn, err := tty.SyscallConn()
	if err != nil {
		return
	}
	foreground := func() (pgid int, err error) {
		if cerr := conn.Control(func(fd uintptr) { pgid, err = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP) }); cerr != nil {
			return 0, cerr
		}
		return pgid, err
	}
	tick := time.NewTicker(titleInterval)
	defer tick.Stop()
	last := ""
	for {
		if pgid, err := foreground(); err == nil {
			if name := processName(pgid); name != "" && name != last {
				last = name
				if out.write(protocol.TerminalTitle, []byte(name)) != nil {
					return
				}
			}
		}
		select {
		case <-exited:
			return
		case <-tick.C:
		}
	}
}
