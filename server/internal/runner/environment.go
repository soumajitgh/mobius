// The environment runner is invoked through Docker's private exec transport.
// Its only listening endpoint is a loopback health probe.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

const MaxFileBytes = 16384

type Operation struct {
	Tool    string `json:"tool"`
	Command string `json:"command,omitempty"`
	Path    string `json:"path,omitempty"`
	Content string `json:"content,omitempty"`
	Seconds int    `json:"seconds,omitempty"`
}

type Result struct {
	Output   string `json:"output"`
	Stderr   string `json:"stderr,omitempty"`
	ExitCode int    `json:"exit_code"`
}

func ServeEnvironment(ctx context.Context) error {
	l, err := net.Listen("tcp", "127.0.0.1:8081")
	if err != nil {
		return err
	}
	defer l.Close()
	return serve(ctx, l)
}

type limitedOutput struct{ buf bytes.Buffer }

func (b *limitedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if left := MaxFileBytes - b.buf.Len(); left > 0 {
		_, _ = b.buf.Write(p[:min(n, left)])
	}
	return n, nil
}

// EnvironmentOperation runs only in the runner executable inside the container.
func EnvironmentOperation(ctx context.Context, raw string, out io.Writer) error {
	var op Operation
	if len(raw) > 100000 || json.Unmarshal([]byte(raw), &op) != nil || op.Seconds < 1 || op.Seconds > 600 {
		return errors.New("invalid runner operation")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(op.Seconds)*time.Second)
	defer cancel()
	result, err := perform(ctx, op)
	if err != nil {
		result.ExitCode = 1
		result.Stderr = err.Error()
	}
	return json.NewEncoder(out).Encode(result)
}

func perform(ctx context.Context, op Operation) (Result, error) {
	var r Result
	switch op.Tool {
	case "execute_command":
		if op.Command == "" || len(op.Command) > MaxFileBytes {
			return r, errors.New("invalid command")
		}
		cmd := exec.CommandContext(ctx, "/bin/bash", "-lc", op.Command)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = time.Second
		var stdout, stderr limitedOutput
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		r.Output = stdout.buf.String()
		r.Stderr = stderr.buf.String()
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				r.ExitCode = exit.ExitCode()
			} else {
				return r, err
			}
		}
		if ctx.Err() != nil {
			r.ExitCode = 124
			r.Stderr += "\ncommand timed out"
		}
	case "read_file":
		f, err := os.OpenFile(op.Path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return r, err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return r, errors.New("expected regular file")
		}
		b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
		if err != nil {
			return r, err
		}
		if len(b) > MaxFileBytes {
			return r, errors.New("file too large")
		}
		r.Output = string(b)
	case "write_file":
		if len(op.Content) > MaxFileBytes {
			return r, errors.New("file too large")
		}
		f, err := os.OpenFile(op.Path, os.O_WRONLY|os.O_CREATE|syscall.O_NONBLOCK, 0644)
		if err != nil {
			return r, err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return r, errors.New("expected regular file")
		}
		if err := f.Truncate(0); err != nil {
			return r, err
		}
		if _, err := f.WriteString(op.Content); err != nil {
			return r, err
		}
	case "inspect_environment":
		r.Output = fmt.Sprintf("%s/%s uid=%d PATH=%s", runtime.GOOS, runtime.GOARCH, os.Getuid(), os.Getenv("PATH"))
	case "health":
		if err := CheckHealth(ctx, LocalURL); err != nil {
			return r, err
		}
		r.Output = "ok"
	default:
		return r, errors.New("unknown runner operation")
	}
	return r, nil
}
