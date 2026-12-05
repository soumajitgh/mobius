package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var envKey = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func (s ProcessSpec) command(roots []string) (*exec.Cmd, error) {
	if !filepath.IsAbs(s.Executable) || strings.ContainsRune(s.Executable, 0) {
		return nil, fmt.Errorf("%w: executable must be an absolute path", ErrInvalidSpec)
	}
	info, err := os.Stat(s.Executable)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("%w: executable must be an executable regular file", ErrInvalidSpec)
	}
	if !filepath.IsAbs(s.WorkingDir) || strings.ContainsRune(s.WorkingDir, 0) {
		return nil, fmt.Errorf("%w: working directory must be an absolute path", ErrInvalidSpec)
	}
	dir, err := filepath.EvalSymlinks(s.WorkingDir)
	if err != nil || !withinWorkingDirs(dir, roots) {
		return nil, fmt.Errorf("%w: working directory must be inside an approved directory", ErrInvalidSpec)
	}
	info, err = os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%w: working directory must be a directory", ErrInvalidSpec)
	}
	for _, arg := range s.Args {
		if strings.ContainsRune(arg, 0) {
			return nil, fmt.Errorf("%w: argument contains a NUL byte", ErrInvalidSpec)
		}
	}
	keys := make(map[string]bool, len(s.Env))
	for _, entry := range s.Env {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || !envKey.MatchString(key) || keys[key] || strings.HasPrefix(key, "MOBIUS_") || strings.ContainsRune(entry, 0) {
			return nil, fmt.Errorf("%w: malformed, duplicate or reserved environment entry", ErrInvalidSpec)
		}
		keys[key] = true
	}
	cmd := exec.Command(s.Executable, s.Args...)
	cmd.Dir = dir
	cmd.Env = append([]string{}, s.Env...)
	return cmd, nil
}

func withinWorkingDirs(dir string, roots []string) bool {
	for _, root := range roots {
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil || !filepath.IsAbs(resolved) {
			continue
		}
		rel, err := filepath.Rel(resolved, dir)
		if err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// Process is a handle for one child. The caller owns the stream handles.
type Process struct {
	pid       int
	startedAt time.Time
	stdin     *stream
	stdout    *stream
	stderr    *stream

	stop        chan struct{}
	cleanupDone chan struct{}
	done        chan struct{}
	// Written once before closing the corresponding channel.
	cleanupErr error
	exit       ExitResult
	waitErr    error
}

func (p *Process) PID() int              { return p.pid }
func (p *Process) Stdin() io.WriteCloser { return p.stdin }
func (p *Process) Stdout() io.ReadCloser { return p.stdout }
func (p *Process) Stderr() io.ReadCloser { return p.stderr }
func (p *Process) Done() <-chan struct{} { return p.done }

// Wait returns the leader's exit result. Stop and Status report group cleanup.
func (p *Process) Wait(ctx context.Context) (ExitResult, error) {
	if err := waitFor(ctx, p.done); err != nil {
		return ExitResult{}, err
	}
	return p.exit, p.waitErr
}

func (p *Process) CloseIO() error {
	return errors.Join(p.stdin.Close(), p.stdout.Close(), p.stderr.Close())
}

func (p *Process) openPipes(cmd *exec.Cmd) (func() error, error) {
	childIn, parentIn, err := os.Pipe()
	if err != nil {
		return func() error { return nil }, err
	}
	cmd.Stdin, p.stdin = childIn, &stream{file: parentIn}
	childEnds := []*os.File{childIn}
	closeChildEnds := func() error { return closeFiles(childEnds) }
	for _, pipe := range []struct {
		child  *io.Writer
		parent **stream
	}{{&cmd.Stdout, &p.stdout}, {&cmd.Stderr, &p.stderr}} {
		read, write, err := os.Pipe()
		if err != nil {
			return closeChildEnds, err
		}
		*pipe.child = write
		*pipe.parent = &stream{file: read}
		childEnds = append(childEnds, write)
	}
	return closeChildEnds, nil
}

func closeFiles(files []*os.File) error {
	var err error
	for _, file := range files {
		err = errors.Join(err, file.Close())
	}
	return err
}

type stream struct {
	file   *os.File
	once   sync.Once
	closed atomic.Bool
	eof    atomic.Bool
	err    error
}

func (s *stream) Read(b []byte) (int, error) {
	if s.eof.Load() {
		return 0, io.EOF
	}
	n, err := s.file.Read(b)
	if err == io.EOF {
		s.eof.Store(true)
		_ = s.Close()
	}
	return n, err
}

func (s *stream) Write(b []byte) (int, error) { return s.file.Write(b) }

func (s *stream) Close() error {
	if s == nil {
		return nil
	}
	s.once.Do(func() {
		s.err = s.file.Close()
		s.closed.Store(true)
	})
	return s.err
}

func waitFor(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
